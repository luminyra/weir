package persistence

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luminyra/weir/internal/domain/mcp"
)

type callSink struct {
	mu   sync.Mutex
	err  error
	rows []mcp.Call
}

func (s *callSink) InsertMCPCalls(_ context.Context, calls []mcp.Call) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.rows = append(s.rows, calls...)
	return nil
}

func (s *callSink) set(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

func (s *callSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rows)
}

func TestCallWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &callSink{}
		w := NewCallWriter(sink, slog.New(slog.DiscardHandler))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- w.Run(ctx) }()
		for range callBatch + 10 {
			w.Record(mcp.Call{})
		}
		time.Sleep(2 * time.Second)
		if sink.count() != callBatch+10 {
			t.Errorf("%d written", sink.count())
		}
		// Calls outlive an outage of the database, but not data it refuses.
		sink.set(errors.New("down"))
		w.Record(mcp.Call{})
		time.Sleep(5 * time.Second)
		sink.set(nil)
		time.Sleep(2 * time.Second)
		if sink.count() != callBatch+11 {
			t.Errorf("%d written after the outage", sink.count())
		}
		sink.set(&pgconn.PgError{Code: "22021"})
		w.Record(mcp.Call{})
		time.Sleep(2 * time.Second)
		sink.set(nil)
		// What waits at the end is written.
		w.Record(mcp.Call{})
		cancel()
		if err := <-done; err != nil || sink.count() != callBatch+12 {
			t.Errorf("%d written at the end, %v", sink.count(), err)
		}
		for range callBuffer + 5 {
			w.Record(mcp.Call{}) // never blocks
		}
	})
}
