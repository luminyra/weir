// Package usage writes usage records to the database in batches, off the
// request path.
package usage

import (
	"context"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/luminyra/weir/internal/store"
)

// Sink stores records.
type Sink interface {
	InsertUsage(ctx context.Context, records []store.Usage) error
	TouchKeys(ctx context.Context, ids []string, t time.Time) error
}

// Config tunes a [Writer].
type Config struct {
	// Buffer is how many records may wait; more are dropped. Zero means
	// 10000.
	Buffer int
	// Batch is the most records one insert writes. Zero means 500.
	Batch int
	// Interval is the longest a record waits. Zero means one second.
	Interval time.Duration
	// Logger receives write failures. Nil uses slog.Default.
	Logger *slog.Logger
}

// Writer batches records. Record never blocks; Run writes.
type Writer struct {
	sink    Sink
	cfg     Config
	ch      chan store.Usage
	dropped atomic.Int64
}

// New returns a writer to sink.
func New(sink Sink, cfg Config) *Writer {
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
	return &Writer{sink: sink, cfg: cfg, ch: make(chan store.Usage, cfg.Buffer)}
}

// Record queues a record, or drops it when the buffer is full.
func (w *Writer) Record(u store.Usage) {
	select {
	case w.ch <- u:
	default:
		if w.dropped.Add(1)%1000 == 1 {
			w.cfg.Logger.Warn("usage buffer full; records dropped", slog.Int64("dropped", w.dropped.Load()))
		}
	}
}

// Dropped returns how many records were dropped.
func (w *Writer) Dropped() int64 { return w.dropped.Load() }

// Run writes records until ctx ends, then writes what is left, waiting up
// to ten seconds.
func (w *Writer) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.cfg.Interval)
	defer ticker.Stop()
	var pending []store.Usage
	for {
		select {
		case u := <-w.ch:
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
		pending = w.write(ctx, pending)
	}
}

// write writes up to one batch and returns what is left. A failed batch
// stays, unless that leaves more than a buffer's worth waiting.
func (w *Writer) write(ctx context.Context, pending []store.Usage) []store.Usage {
	if len(pending) == 0 {
		return pending
	}
	n := min(len(pending), w.cfg.Batch)
	batch := pending[:n]
	if err := w.sink.InsertUsage(ctx, batch); err != nil {
		w.cfg.Logger.Error("cannot write usage records", slog.Int("records", n), slog.Any("error", err))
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
		w.cfg.Logger.Warn("cannot record when keys were used", slog.Any("error", err))
	}
	return slices.Delete(pending, 0, n)
}
