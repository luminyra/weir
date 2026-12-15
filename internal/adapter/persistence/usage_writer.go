package persistence

import (
	"context"
	"log/slog"
	"slices"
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

// Dropped returns how many records were dropped.
func (w *UsageWriter) Dropped() int64 { return w.dropped.Load() }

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

// write writes up to one batch and returns what is left. A failed batch
// stays, unless that leaves more than a buffer's worth waiting.
func (w *UsageWriter) write(ctx context.Context, pending []Usage) []Usage {
	if len(pending) == 0 {
		return pending
	}
	n := min(len(pending), w.cfg.Batch)
	batch := pending[:n]
	ctx, span := w.tracer.Start(ctx, "usage.write", trace.WithNewRoot(), trace.WithAttributes(attribute.Int("weir.usage.records", n)))
	defer span.End()
	if err := w.sink.InsertUsage(ctx, batch); err != nil {
		span.SetStatus(codes.Error, err.Error())
		if time.Since(w.lastFailure) >= time.Minute {
			w.lastFailure = time.Now()
			w.cfg.Logger.ErrorContext(ctx, "cannot write usage records", slog.Int("records", n), slog.Any("error", err))
		}
		if len(pending) > w.cfg.Buffer {
			w.dropped.Add(int64(n))
			return slices.Delete(pending, 0, n)
		}
		return pending
	}
	ids := make([]string, 0, n)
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
	return slices.Delete(pending, 0, n)
}
