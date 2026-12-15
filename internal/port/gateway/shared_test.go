package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/resil"
	"github.com/luminyra/weir/internal/adapter/provider"
)

type cooldownStore struct {
	mu  sync.Mutex
	got []upstream.Cooldown
	ch  chan struct{}
}

func (s *cooldownStore) SetCooldown(_ context.Context, c upstream.Cooldown) error {
	s.mu.Lock()
	s.got = append(s.got, c)
	s.mu.Unlock()
	s.ch <- struct{}{}
	return nil
}

// adopt serves the member and key of another env, as a second instance of
// one deployment would.
func (e *env) adopt(o *env) {
	e.keys.mu.Lock()
	e.keys.keys[o.keyRec.ID] = o.keyRec
	e.keys.mu.Unlock()
	e.data.Members = append(e.data.Members, o.member)
	e.apply()
}

func TestCooldownShared(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	})
	good := newFake(t, openAIUpstream)
	providers := []upstream.Provider{
		newProvider("A", "anthropic", map[string]string{"anthropic": bad.srv.URL}),
		newProvider("b", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}
	routes := []routing.Route{newRoute("m", routing.StrategyPriority, target("A", "up-model", 10, 0), target("b", "up-model", 1, 0))}
	store := &cooldownStore{ch: make(chan struct{}, 4)}
	e := newEnv(t, providers, routes, func(o *Options) { o.Cooldowns = store })
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	select {
	case <-store.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("cooldown not shared")
	}
	c := store.got[0]
	if c.Target != "a|up-model" || c.RateLimit || !c.Until.Equal(e.clock.now().Add(10*time.Second)) {
		t.Errorf("cooldown = %+v", c)
	}

	// Another instance that hears of it skips the target at once.
	other := newEnv(t, providers, routes)
	other.gw.ApplyCooldowns(c, upstream.Cooldown{Target: "b|up-model", Until: other.clock.now().Add(-time.Second)})
	other.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if bad.calls.Load() != 1 || other.rec.last(t).Attempts != 1 {
		t.Errorf("cooled target called %d times, %d attempts", bad.calls.Load(), other.rec.last(t).Attempts)
	}
	// A shorter cooldown does not cut a longer one short.
	other.gw.ApplyCooldowns(upstream.Cooldown{Target: "a|up-model", Until: other.clock.now().Add(time.Second)})
	other.clock.advance(5 * time.Second)
	other.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if bad.calls.Load() != 1 {
		t.Errorf("shorter cooldown replaced the longer one")
	}
}

// fullStore is a counter store in which every key has used its limit, as
// when other instances took the minute's requests.
type fullStore struct{ adds int }

func (s *fullStore) Add(context.Context, string, int64, time.Duration) (int64, error) {
	s.adds++
	return 1 << 20, nil
}
func (s *fullStore) Load(context.Context, string) (int64, error) { return 1 << 20, nil }

func TestSharedKeyRateLimit(t *testing.T) {
	up := newFake(t, openAIUpstream)
	providers := []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}
	routes := []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))}

	// Two instances on one store hold the key to its limit together.
	counters := resil.NewMemoryCounterStore()
	share := func(o *Options) { o.Counters = counters; o.DefaultRPM = 3 }
	e1 := newEnv(t, providers, routes, share)
	e2 := newEnv(t, providers, routes, share)
	e2.adopt(e1)
	if r := e1.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("first: %d %s", r.status, r.body)
	}
	if r := e2.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("second instance: %d %s", r.status, r.body)
	}
	if counters.Len() == 0 {
		t.Error("the shared store was not used")
	}

	// The shared count turns away what the local limiter would admit.
	full := &fullStore{}
	e3 := newEnv(t, providers, routes, func(o *Options) { o.Counters = full; o.DefaultRPM = 600 })
	r := e3.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 429 || e3.rec.last(t).ErrorKind != "key_rate_limit" || full.adds == 0 {
		t.Errorf("over the shared limit: %d %s", r.status, r.body)
	}
}

func TestRendezvous(t *testing.T) {
	cands := make([]candidate, 4)
	for i := range cands {
		cands[i] = candidate{up: &Upstream{Name: "p" + strconv.Itoa(i)}, target: routing.Target{Model: "m", Weight: 1}, endpoint: provider.Endpoint{}}
	}
	cands[3].target.Weight = 3
	rendezvous := func(cs []candidate, seed string) candidate {
		return cs[rendezvous(len(cs), seed, func(i int) string { return cs[i].targetID() }, func(i int) int { return max(cs[i].target.Weight, 1) })]
	}
	counts := map[string]int{}
	moved := 0
	for i := range 6000 {
		seed := "key|" + strconv.Itoa(i)
		got := rendezvous(cands, seed)
		if again := rendezvous(cands, seed); again.id() != got.id() {
			t.Fatal("not deterministic")
		}
		counts[got.id()]++
		// Without p0, only p0's sessions move.
		if after := rendezvous(cands[1:], seed); after.id() != got.id() {
			if got.id() != "p0|m" {
				t.Fatalf("session of %s moved to %s", got.id(), after.id())
			}
			moved++
		}
	}
	if moved != counts["p0|m"] {
		t.Errorf("moved %d, p0 had %d", moved, counts["p0|m"])
	}
	// Weight 3 of 6 wins about half.
	if n := counts["p3|m"]; n < 2700 || n > 3300 {
		t.Errorf("weights not honored: %v", counts)
	}
	for _, id := range []string{"p0|m", "p1|m", "p2|m"} {
		if n := counts[id]; n < 800 || n > 1200 {
			t.Errorf("weights not honored: %v", counts)
		}
	}
}
