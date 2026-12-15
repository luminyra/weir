package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestLongCache(t *testing.T) {
	for body, want := range map[string]bool{
		`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`: true,
		`{"system":[{"type":"text","text":"x","cache_control":{"ttl":"1h","type":"ephemeral"}}]}`:                               true,
		`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}]}]}`:            false,
		`{"messages":[{"role":"user","content":"1h"}],"ttl":"1h"}`:                                                              false,
		`{"cache_control":{"ttl":"5m"},"note":"1h"}`:                                                                            false,
		`not json "1h"`: false,
	} {
		if got := longCache([]byte(body)); got != want {
			t.Errorf("%s: %v", body, got)
		}
	}
}

func TestStickinessMode(t *testing.T) {
	for _, c := range []struct {
		rt   routing.Route
		want routing.Stickiness
	}{
		{routing.Route{}, routing.StickyOff},
		{routing.Route{Sticky: true}, routing.StickyAuto},
		{routing.Route{Sticky: true, Stickiness: routing.StickySession}, routing.StickySession},
	} {
		if got := stickiness(&c.rt); got != c.want {
			t.Errorf("%+v: %s", c.rt, got)
		}
	}
}

// sharedSessions is an AffinityStore in memory.
type sharedSessions struct {
	mu    sync.Mutex
	m     map[string]warm
	saved chan struct{}
	fail  bool
}

func (s *sharedSessions) SaveAffinity(_ context.Context, key, target string, until time.Time) error {
	s.mu.Lock()
	s.m[key] = warm{target: target, until: until}
	s.mu.Unlock()
	s.saved <- struct{}{}
	return nil
}

func (s *sharedSessions) Affinity(_ context.Context, key string) (string, time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return "", time.Time{}, false, errors.New("down")
	}
	w, ok := s.m[key]
	return w.target, w.until, ok, nil
}

func TestAutoStickiness(t *testing.T) {
	a, b := newFake(t, openAIUpstream), newFake(t, openAIUpstream)
	rt := newRoute("m", routing.StrategyWeighted, target("a", "up-model", 0, 1), target("b", "up-model", 0, 1))
	rt.Sticky = true
	n := 0
	shared := &sharedSessions{m: map[string]warm{}, saved: make(chan struct{}, 10)}
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": a.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": b.srv.URL + "/v1"}),
	}, []routing.Route{rt}, func(o *Options) {
		o.rnd = func(k int) int { n++; return n % k }
		o.Sessions = shared
	})
	send := func(env *env, session, body string) string {
		t.Helper()
		r := env.do(http.MethodPost, "/v1/messages", body, map[string]string{"X-Api-Key": e.key, "X-Session-Id": session})
		if r.status != 200 {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
		return env.rec.last(t).Provider
	}
	plain := fmt.Sprintf(messagesBody, "m")
	// A session stays on the target that served it while its cache is warm,
	// though the strategy alternates.
	first := send(e, "s1", plain)
	<-shared.saved
	for range 4 {
		e.clock.advance(time.Minute)
		if got := send(e, "s1", plain); got != first {
			t.Fatalf("moved from %s to %s while warm", first, got)
		}
	}
	// Another instance learns it from the shared store.
	other := newEnv(t, e.data.Providers, []routing.Route{rt}, func(o *Options) { o.Sessions = shared })
	other.adopt(e)
	other.clock.t = e.clock.now()
	if got := send(other, "s1", plain); got != first {
		t.Errorf("other instance chose %s, the session is on %s", got, first)
	}
	// Once the cache has gone cold the strategy chooses again.
	e.clock.advance(6 * time.Minute)
	moved := false
	for range 4 {
		e.clock.advance(6 * time.Minute)
		moved = moved || send(e, "s1", plain) != first
	}
	if !moved {
		t.Error("a cold session never moved")
	}
	// A request with a 1h cache breakpoint keeps its session an hour.
	long := `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":[{"type":"text","text":"hi","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`
	at := send(e, "s2", long)
	for range 3 {
		e.clock.advance(15 * time.Minute)
		if got := send(e, "s2", plain); got != at {
			t.Fatalf("moved from %s to %s within the hour", at, got)
		}
	}
	// A warm target that fails loses the session to the one that served.
	bad := a
	if at == "b" {
		bad = b
	}
	bad.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	})
	now := send(e, "s2", plain)
	if now == at {
		t.Fatalf("stayed on the failing %s", at)
	}
	bad.setHandler(openAIUpstream)
	e.clock.advance(time.Minute)
	if got := send(e, "s2", plain); got != now {
		t.Errorf("went back to %s", got)
	}
}

func TestStickinessOff(t *testing.T) {
	a, b := newFake(t, openAIUpstream), newFake(t, openAIUpstream)
	rt := newRoute("m", routing.StrategyWeighted, target("a", "up-model", 0, 1), target("b", "up-model", 0, 1))
	rt.Sticky, rt.Stickiness = false, routing.StickyOff
	n := 0
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": a.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": b.srv.URL + "/v1"}),
	}, []routing.Route{rt}, func(o *Options) { o.rnd = func(k int) int { n++; return n % k } })
	for range 4 {
		e.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "m"), map[string]string{"Authorization": "Bearer " + e.key, "X-Session-Id": "s1"})
	}
	if a.calls.Load() != 2 || b.calls.Load() != 2 {
		t.Errorf("a %d, b %d", a.calls.Load(), b.calls.Load())
	}
	if e.gw.affinity.len() != 0 {
		t.Error("remembered a session")
	}
}

func TestAffinityBounds(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	shared := &sharedSessions{m: map[string]warm{}, saved: make(chan struct{}, 10), fail: true}
	a := newAffinity(2, shared, slog.New(slog.DiscardHandler))
	ctx := context.Background()
	a.set(ctx, "k1", "t1", now, time.Minute)
	a.set(ctx, "k2", "t2", now, time.Hour)
	for range 2 {
		<-shared.saved
	}
	// Full: what went cold makes room first.
	a.set(ctx, "k3", "t3", now.Add(2*time.Minute), time.Minute)
	<-shared.saved
	if a.len() != 2 || a.get(ctx, "k2", now.Add(2*time.Minute)) != "t2" || a.get(ctx, "k1", now.Add(2*time.Minute)) != "" {
		t.Errorf("after sweep: %v", a.m)
	}
	// Then any entry goes.
	a.set(ctx, "k4", "t4", now.Add(2*time.Minute), time.Minute)
	<-shared.saved
	if a.len() != 2 || a.get(ctx, "k4", now.Add(2*time.Minute)) != "t4" {
		t.Errorf("after eviction: %v", a.m)
	}
	// A shorter cache does not cut a longer one short; a repeat within
	// affinitySaveEvery is not written again.
	a = newAffinity(2, shared, slog.New(slog.DiscardHandler))
	a.set(ctx, "k2", "t2", now, time.Hour)
	<-shared.saved
	a.set(ctx, "k2", "t2", now.Add(3*time.Minute), time.Minute)
	if a.get(ctx, "k2", now.Add(30*time.Minute)) != "t2" {
		t.Error("a longer cache was cut short")
	}
	select {
	case <-shared.saved:
		t.Error("saved a repeat")
	default:
	}
	// A failing shared store answers nothing.
	if got := a.get(ctx, "unknown", now); got != "" {
		t.Errorf("got %q", got)
	}
	if newAffinity(0, nil, nil).max != defaultMaxSessions {
		t.Error("default bound")
	}
}
