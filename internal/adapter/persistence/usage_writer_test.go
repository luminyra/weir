package persistence

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/weir/internal/domain/usage"
)

type memorySink struct {
	mu       sync.Mutex
	batches  [][]Usage
	touched  []string
	closed   []string // the requests CloseUsage wrote
	fail     int      // fail this many inserts
	touchErr error
	refuse   map[string]string // the SQLSTATE a request ID is refused with
}

type stateError string

func (e stateError) Error() string    { return "refused with " + string(e) }
func (e stateError) SQLState() string { return string(e) }

func (s *memorySink) InsertUsage(_ context.Context, records []Usage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		return errors.New("db down")
	}
	for _, r := range records {
		if state := s.refuse[r.RequestID]; state != "" {
			return fmt.Errorf("insert: %w", stateError(state))
		}
	}
	s.batches = append(s.batches, append([]Usage(nil), records...))
	return nil
}

func (s *memorySink) CloseUsage(_ context.Context, record Usage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = append(s.closed, record.RequestID)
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
	if w.dropped.Load() != 3 {
		t.Errorf("dropped %d", w.dropped.Load())
	}
	// A database that keeps refusing loses the oldest batch rather than
	// growing without bound.
	s.fail = 100
	left := w.write(t.Context(), []Usage{usageOf(""), usageOf(""), usageOf("")})
	if len(left) != 1 || w.dropped.Load() != 5 {
		t.Errorf("left %d, dropped %d", len(left), w.dropped.Load())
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

// A record the database refuses is dropped alone; it neither holds up nor
// loses the others, wherever it is in the batch.
func TestRefusedRecord(t *testing.T) {
	for _, at := range [][]int{{0}, {50}, {99}, {0, 1, 42, 99}} {
		s := &memorySink{refuse: map[string]string{"bad": "22021"}}
		w := NewUsageWriter(s, UsageWriterConfig{Logger: quiet})
		var pending []Usage
		for i := range 100 {
			u := usageOf(fmt.Sprint("k", i))
			if slices.Contains(at, i) {
				u.KeyID, u.RequestID = "bad", "bad"
			}
			pending = append(pending, u)
		}
		if left := w.write(t.Context(), pending); len(left) != 0 {
			t.Errorf("%v: %d left", at, len(left))
		}
		if s.count() != 100-len(at) || w.dropped.Load() != int64(len(at)) || len(s.touched) != 100-len(at) || slices.Contains(s.touched, "bad") {
			t.Errorf("%v: wrote %d, dropped %d, touched %d", at, s.count(), w.dropped.Load(), len(s.touched))
		}
	}
}

// Only an error of the data drops records: one of the database's state
// keeps those not yet written, and a record stored before is not lost.
func TestRefusedRecordStates(t *testing.T) {
	for state, want := range map[string]struct{ left, wrote, dropped int }{
		"22003": {0, 3, 1}, // out of range
		"23514": {0, 3, 1}, // check violation
		"54000": {0, 3, 1}, // program limit
		"23505": {0, 3, 0}, // stored by an earlier try
		"53300": {4, 0, 0}, // too many connections
		"40001": {4, 0, 0}, // serialization failure
	} {
		s := &memorySink{refuse: map[string]string{"bad": state}}
		w := NewUsageWriter(s, UsageWriterConfig{Logger: quiet})
		bad := usageOf("b")
		bad.RequestID = "bad"
		left := w.write(t.Context(), []Usage{usageOf("a"), usageOf("a"), bad, usageOf("a")})
		if len(left) != want.left || s.count() != want.wrote || w.dropped.Load() != int64(want.dropped) {
			t.Errorf("%s: left %d, wrote %d, dropped %d", state, len(left), s.count(), w.dropped.Load())
		}
		if (len(s.closed) == 1) != (state == "23505") {
			t.Errorf("%s: closed %v", state, s.closed)
		}
	}
	// The database goes away while a refused batch is split.
	s := &memorySink{refuse: map[string]string{"bad": "22021", "down": "57P01"}}
	w := NewUsageWriter(s, UsageWriterConfig{Logger: quiet})
	bad, down := usageOf("b"), usageOf("c")
	bad.RequestID, down.RequestID = "bad", "down"
	if left := w.write(t.Context(), []Usage{bad, usageOf("a"), down, usageOf("a")}); len(left) != 2 || left[0].ID != down.ID || s.count() != 1 || w.dropped.Load() != 1 {
		t.Errorf("left %d, wrote %d, dropped %d", len(left), s.count(), w.dropped.Load())
	}
}

func TestCleanUsage(t *testing.T) {
	events := []usage.RoutingEvent{{Provider: "p\xff"}}
	u := cleanUsage(Usage{Route: strings.Repeat("密", 1000), RequestID: "a\x00b", UserAgent: "x\xe4\xbd", RoutingEvents: events})
	if len(u.Route) != 510 || !utf8.ValidString(u.Route) || u.RequestID != "ab" || u.UserAgent != "x" || u.RoutingEvents[0].Provider != "p" {
		t.Errorf("%+v", u)
	}
	if events[0].Provider != "p\xff" {
		t.Error("changed the caller's events")
	}
}
