package persistence

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"
)

type memorySink struct {
	mu       sync.Mutex
	batches  [][]Usage
	touched  []string
	fail     int // fail this many inserts
	touchErr error
}

func (s *memorySink) InsertUsage(_ context.Context, records []Usage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		return errors.New("db down")
	}
	s.batches = append(s.batches, append([]Usage(nil), records...))
	return nil
}

func (s *memorySink) TouchKeys(_ context.Context, ids []string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.touched = append(s.touched, ids...)
	return s.touchErr
}

func (s *memorySink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func usageOf(key string) Usage {
	return Usage{ID: uuid.NewV7(), CreatedAt: time.Now(), KeyID: key, Status: 200}
}

var quiet = slog.New(slog.DiscardHandler)

func TestBatchesAndShutdown(t *testing.T) {
	s := &memorySink{}
	w := NewUsageWriter(s, UsageWriterConfig{Batch: 3, Interval: time.Hour, Logger: quiet})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- w.Run(ctx) }()
	for _, k := range []string{"a", "b", "a", "c"} {
		w.Record(usageOf(k))
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.count() < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.count() != 3 {
		t.Fatalf("a full batch was not written: %d", s.count())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if s.count() != 4 {
		t.Errorf("shutdown left records: %d", s.count())
	}
	if len(s.touched) != 3 {
		t.Errorf("touched %v", s.touched)
	}
}

func TestIntervalAndRetry(t *testing.T) {
	s := &memorySink{fail: 1, touchErr: errors.New("no")}
	w := NewUsageWriter(s, UsageWriterConfig{Interval: 10 * time.Millisecond, Logger: quiet})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = w.Run(ctx) }()
	w.Record(usageOf("a"))
	deadline := time.Now().Add(5 * time.Second)
	for s.count() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.count() != 1 {
		t.Errorf("record not retried after a failure: %d", s.count())
	}
}

func TestDropWhenFull(t *testing.T) {
	s := &memorySink{}
	w := NewUsageWriter(s, UsageWriterConfig{Buffer: 2, Batch: 2, Logger: quiet})
	for range 5 {
		w.Record(usageOf(""))
	}
	if w.Dropped() != 3 {
		t.Errorf("dropped %d", w.Dropped())
	}
	// A database that keeps refusing loses the oldest batch rather than
	// growing without bound.
	s.fail = 100
	left := w.write(t.Context(), []Usage{usageOf(""), usageOf(""), usageOf("")})
	if len(left) != 1 || w.Dropped() != 5 {
		t.Errorf("left %d, dropped %d", len(left), w.Dropped())
	}
	left = w.write(t.Context(), left)
	if len(left) != 1 {
		t.Errorf("a failed small batch was dropped: %d", len(left))
	}
}

func TestShutdownGivesUp(t *testing.T) {
	s := &memorySink{fail: 1000}
	w := NewUsageWriter(s, UsageWriterConfig{Logger: quiet})
	w.Record(usageOf("a"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if s.count() != 0 {
		t.Error("written despite failures")
	}
}

func TestDefaults(t *testing.T) {
	w := NewUsageWriter(&memorySink{}, UsageWriterConfig{})
	if w.cfg.Buffer != 10000 || w.cfg.Batch != 500 || w.cfg.Interval != time.Second || w.cfg.Logger == nil {
		t.Errorf("%+v", w.cfg)
	}
}

func TestUsageBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &memorySink{fail: 100}
		attempts := func() int {
			s.mu.Lock()
			defer s.mu.Unlock()
			return 100 - s.fail
		}
		w := NewUsageWriter(s, UsageWriterConfig{Batch: 1, Interval: time.Second, Logger: quiet})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go w.Run(ctx)
		for range 50 {
			w.Record(Usage{})
		}
		synctest.Wait()
		if got := attempts(); got != 1 {
			t.Errorf("%d writes before tick", got)
		}
		time.Sleep(2500 * time.Millisecond)
		synctest.Wait()
		if got := attempts(); got != 2 {
			t.Errorf("%d writes after backoff", got)
		}
	})
}
