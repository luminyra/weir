package inference

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
)

func TestStickinessMode(t *testing.T) {
	for _, c := range []struct {
		rt   routing.Route
		want routing.Stickiness
	}{
		{routing.Route{}, routing.StickyOff},
		{routing.Route{Sticky: true}, routing.StickyAuto},
		{routing.Route{Sticky: true, Stickiness: routing.StickySession}, routing.StickySession},
	} {
		if got := Stickiness(&c.rt); got != c.want {
			t.Errorf("%+v: %s", c.rt, got)
		}
	}
}

// sessions is an AffinityStore in memory.
type sessions struct {
	mu    sync.Mutex
	m     map[string]warm
	saved chan struct{}
	fail  bool
}

func (s *sessions) SaveAffinity(_ context.Context, key, target string, until time.Time) error {
	s.mu.Lock()
	s.m[key] = warm{target: target, until: until}
	s.mu.Unlock()
	s.saved <- struct{}{}
	return nil
}

func (s *sessions) Affinity(_ context.Context, key string) (string, time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return "", time.Time{}, false, errors.New("down")
	}
	w, ok := s.m[key]
	return w.target, w.until, ok, nil
}

func TestAffinityBounds(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	shared := &sessions{m: map[string]warm{}, saved: make(chan struct{}, 10), fail: true}
	a := newAffinity(2, shared, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	a.Set(ctx, "k1", "t1", now, time.Minute)
	a.Set(ctx, "k2", "t2", now, time.Hour)
	for range 2 {
		<-shared.saved
	}
	// Full: what went cold makes room first.
	a.Set(ctx, "k3", "t3", now.Add(2*time.Minute), time.Minute)
	<-shared.saved
	if a.Len() != 2 || a.Get(ctx, "k2", now.Add(2*time.Minute)) != "t2" || a.Get(ctx, "k1", now.Add(2*time.Minute)) != "" {
		t.Errorf("after sweep: %v", a.m)
	}
	// Then any entry goes.
	a.Set(ctx, "k4", "t4", now.Add(2*time.Minute), time.Minute)
	<-shared.saved
	if a.Len() != 2 || a.Get(ctx, "k4", now.Add(2*time.Minute)) != "t4" {
		t.Errorf("after eviction: %v", a.m)
	}
	// A shorter cache does not cut a longer one short; a repeat within
	// affinitySaveEvery is not written again.
	a = newAffinity(2, shared, slog.New(slog.DiscardHandler))
	a.Set(ctx, "k2", "t2", now, time.Hour)
	<-shared.saved
	a.Set(ctx, "k2", "t2", now.Add(affinitySaveEvery/2), time.Minute)
	if a.Get(ctx, "k2", now.Add(30*time.Minute)) != "t2" {
		t.Error("a longer cache was cut short")
	}
	// Set records the save time synchronously, even when the shared
	// write has not yet run. Inspect it before waiting for the next save.
	if !a.m["k2"].saved.Equal(now) {
		t.Error("saved a repeat")
	}
	a.Set(ctx, "k2", "t2", now.Add(affinitySaveEvery), time.Minute)
	if !a.m["k2"].saved.Equal(now.Add(affinitySaveEvery)) {
		t.Fatal("did not save at the next interval")
	}
	<-shared.saved
	// A failing shared store answers nothing.
	if got := a.Get(ctx, "unknown", now); got != "" {
		t.Errorf("got %q", got)
	}
	if newAffinity(0, nil, nil).max != defaultMaxSessions {
		t.Error("default bound")
	}
}

func TestSessionLRU(t *testing.T) {
	a := newAffinity(2, nil, nil)
	now := time.Now()
	for range 20 {
		a.Set(t.Context(), "a", "1", now, time.Hour)
		a.Set(t.Context(), "b", "2", now, time.Hour)
		a.Get(t.Context(), "a", now)
		a.Set(t.Context(), "c", "3", now, time.Hour)
		if a.Get(t.Context(), "a", now) != "1" || a.Get(t.Context(), "b", now) != "" {
			t.Fatal("lost recent session")
		}
	}
}
