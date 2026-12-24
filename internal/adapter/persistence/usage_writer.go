package persistence

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// UsageSink stores records.
type UsageSink interface {
	InsertUsage(ctx context.Context, records []Usage) error
	// CloseUsage writes one in place of what is stored of its request.
	CloseUsage(ctx context.Context, record Usage) error
	TouchKeys(ctx context.Context, ids []string, t time.Time) error
}

// UsageWriterConfig tunes a [UsageWriter].
type UsageWriterConfig struct {
	// Buffer is how many records may wait; more are dropped. Zero means
	// 10000.
	Buffer int
	// Batch is the most records one insert writes. Zero means 500.
	Batch int
	// Interval is the longest a record waits. Zero means one second.
	Interval time.Duration
	// Logger receives write failures. Nil uses slog.Default.
	Logger *slog.Logger
	// TracerProvider traces each batch written, in a trace of its own;
	// nil traces none.
	TracerProvider trace.TracerProvider
}

// UsageWriter batches records. Record never blocks; Run writes.
type UsageWriter struct {
	sink        UsageSink
	cfg         UsageWriterConfig
	ch          chan Usage
	dropped     atomic.Int64
	tracer      trace.Tracer
	lastFailure time.Time // written only by Run
}

// New returns a writer to sink.
func NewUsageWriter(sink UsageSink, cfg UsageWriterConfig) *UsageWriter {
	if cfg.Buffer <= 0 {
		cfg.Buffer = 10000
	}
	if cfg.Batch <= 0 {
		cfg.Batch = 500
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	tp := cfg.TracerProvider
	if tp == nil {
		tp = noop.NewTracerProvider()
	}
	return &UsageWriter{sink: sink, cfg: cfg, ch: make(chan Usage, cfg.Buffer), tracer: tp.Tracer("github.com/luminyra/weir")}
}

// Record queues a record, or drops it when the buffer is full.
func (w *UsageWriter) Record(u Usage) {
	select {
	case w.ch <- u:
	default:
		if w.dropped.Add(1)%1000 == 1 {
			w.cfg.Logger.Warn("usage buffer full; records dropped", slog.Int64("dropped", w.dropped.Load()),
				slog.String("request_id", u.RequestID), slog.String("trace_id", u.TraceID))
		}
	}
}

// Run writes records until ctx ends, then writes what is left, waiting up
// to ten seconds.
func (w *UsageWriter) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.cfg.Interval)
	defer ticker.Stop()
	var pending []Usage
	input := w.ch
	delay := w.cfg.Interval
	for {
		select {
		case u := <-input:
			pending = append(pending, u)
			if len(pending) < w.cfg.Batch {
				continue
			}
		case <-ticker.C:
		case <-ctx.Done():
		drain:
			for {
				select {
				case u := <-w.ch:
					pending = append(pending, u)
				default:
					break drain
				}
			}
			flush, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			for len(pending) > 0 && flush.Err() == nil {
				before := len(pending)
				if pending = w.write(flush, pending); len(pending) == before {
					break // the database refuses; do not spin
				}
			}
			cancel()
			if len(pending) > 0 {
				w.cfg.Logger.Error("usage records lost at shutdown", slog.Int("records", len(pending)))
			}
			return nil
		}
		before := len(pending)
		pending = w.write(ctx, pending)
		if before > 0 && len(pending) == before {
			// Leave new records in the bounded channel. A full batch cannot
			// trigger further attempts until the retry timer fires.
			input = nil
			ticker.Reset(delay)
			if delay < time.Minute {
				delay = min(delay*2, time.Minute)
			}
		} else if input == nil {
			input = w.ch
			delay = w.cfg.Interval
			ticker.Reset(delay)
		}
	}
}

// write writes up to one batch and returns what is left. What the database
// could not take stays, unless that leaves more than a buffer's worth
// waiting; a record it refuses is dropped alone.
func (w *UsageWriter) write(ctx context.Context, pending []Usage) []Usage {
	if len(pending) == 0 {
		return pending
	}
	n := min(len(pending), w.cfg.Batch)
	ctx, span := w.tracer.Start(ctx, "usage.write", trace.WithNewRoot(), trace.WithAttributes(attribute.Int("weir.usage.records", n)))
	defer span.End()
	done, written, err := w.insert(ctx, pending[:n])
	w.touch(ctx, written)
	pending = slices.Delete(pending, 0, done)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		if time.Since(w.lastFailure) >= time.Minute {
			w.lastFailure = time.Now()
			w.cfg.Logger.ErrorContext(ctx, "cannot write usage records", slog.Int("records", n-done), slog.Any("error", err))
		}
		if len(pending) > w.cfg.Buffer {
			w.dropped.Add(int64(n - done))
			return slices.Delete(pending, 0, n-done)
		}
	}
	return pending
}

// insert writes a batch. When the database refuses the data of a record,
// which fails the whole statement however often it is tried, insert halves
// the batch until that record is alone, and drops it. It returns how many
// records from the first are done with, those of them that were written,
// and the error that stopped it.
func (w *UsageWriter) insert(ctx context.Context, batch []Usage) (done int, written []Usage, err error) {
	err = w.sink.InsertUsage(ctx, batch)
	switch {
	case err == nil:
		return len(batch), slices.Clip(batch), nil
	case !refusesData(err):
		return 0, nil, err
	case len(batch) == 1 && sqlState(err) == "23505":
		// An earlier try stored it, though its answer was lost; or it is
		// logged as interrupted, since the ledger could not take it.
		if err := w.sink.CloseUsage(ctx, batch[0]); err != nil {
			return 0, nil, err
		}
		return 1, slices.Clip(batch), nil
	case len(batch) == 1:
		w.dropped.Add(1)
		w.cfg.Logger.ErrorContext(ctx, "usage record dropped: the database refuses it", slog.String("id", batch[0].ID.String()),
			slog.String("request_id", batch[0].RequestID), slog.String("trace_id", batch[0].TraceID), slog.Any("error", err))
		return 1, nil, nil
	}
	half := len(batch) / 2
	done, written, err = w.insert(ctx, batch[:half])
	if err != nil {
		return done, written, err
	}
	more, rest, err := w.insert(ctx, batch[half:])
	return done + more, append(written, rest...), err
}

// refusesData reports an error that lies in the records rather than in the
// database's state, so that trying again cannot help: a data exception, a
// broken constraint or a value beyond a limit.
func refusesData(err error) bool {
	state := sqlState(err)
	return strings.HasPrefix(state, "22") || strings.HasPrefix(state, "23") || strings.HasPrefix(state, "54")
}

// touch records when the keys of the records written were used.
func (w *UsageWriter) touch(ctx context.Context, batch []Usage) {
	if len(batch) == 0 {
		return
	}
	ids := make([]string, 0, len(batch))
	var latest time.Time
	for _, u := range batch {
		if u.KeyID != "" && !slices.Contains(ids, u.KeyID) {
			ids = append(ids, u.KeyID)
		}
		if u.CreatedAt.After(latest) {
			latest = u.CreatedAt
		}
	}
	if err := w.sink.TouchKeys(ctx, ids, latest); err != nil {
		w.cfg.Logger.WarnContext(ctx, "cannot record when keys were used", slog.Any("error", err))
	}
}
