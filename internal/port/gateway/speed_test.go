package gateway

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestSpeedsRankAndExplore(t *testing.T) {
	s := newSpeeds()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	ids := []string{"a", "b", "c"}
	key := func(i int) (speed, bool) { return s.get(ids[i]) }
	zero := func(int) int { return 0 }
	if got := s.fastest(3, key, now, zero); got != 0 {
		t.Errorf("untested first: %d", got)
	}
	set := func(id string, ttft, tps float64, at time.Time) {
		s.mu.Lock()
		s.m[id] = speed{TTFT: ttft, TPS: tps, Samples: 1, At: at}
		s.mu.Unlock()
	}
	set("a", 2, 0, now)
	set("b", 1, 0, now)
	if got := s.fastest(3, key, now, zero); got != 2 {
		t.Errorf("c is untested: %d", got)
	}
	set("c", 3, 0, now)
	if got := s.fastest(3, key, now, zero); got != 1 {
		t.Errorf("lowest time to first token: %d", got)
	}
	// With every speed known, a quick writer beats a quick starter.
	set("a", 0.5, 100, now) // 0.5 + 2.56
	set("b", 0.2, 20, now)  // 0.2 + 12.8
	set("c", 1, 200, now)   // 1 + 1.28
	if got := s.fastest(3, key, now, zero); got != 2 {
		t.Errorf("by expected reply time: %d", got)
	}
	// A stale measurement is taken again.
	set("a", 9, 0, now.Add(-speedStale-time.Second))
	if got := s.fastest(3, key, now, zero); got != 0 {
		t.Errorf("stale: %d", got)
	}
	// One request in speedExplore goes anywhere.
	calls := 0
	rnd := func(n int) int {
		calls++
		if calls == 1 {
			return n - 1
		}
		return 1
	}
	if got := s.fastest(3, key, now, rnd); got != 1 {
		t.Errorf("explore: %d", got)
	}
	if got := s.fastest(1, key, now, zero); got != 0 {
		t.Errorf("one: %d", got)
	}
}

func TestSpeedsObserve(t *testing.T) {
	s := newSpeeds()
	up := &Upstream{}
	up.Name = "p"
	c := candidate{up: up, target: routing.Target{Provider: "p", Model: "m"}}
	at := time.Now()
	s.observe(c, at, time.Second, 100, time.Second)
	s.observe(c, at, 2*time.Second, 100, 50*time.Millisecond) // too short to rate
	s.observe(c, at, -time.Second, 0, 0)                      // ignored
	sp, ok := s.get("p|m")
	if !ok || sp.Samples != 2 || sp.TTFT != 1.3 || sp.TPS != 100 {
		t.Errorf("speed %+v", sp)
	}
}

func TestFastestStrategy(t *testing.T) {
	slow := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		time.Sleep(60 * time.Millisecond)
		openAIUpstream(w, r, body)
	})
	quick := newFake(t, openAIUpstream)
	rt := newRoute("m", routing.StrategyFastest, target("slow", "up-model", 5, 0), target("quick", "up-model", 0, 0))
	e := newEnv(t, []upstream.Provider{
		newProvider("slow", "openai-compatible", map[string]string{"openai": slow.srv.URL + "/v1"}),
		newProvider("quick", "openai-compatible", map[string]string{"openai": quick.srv.URL + "/v1"}),
	}, []routing.Route{rt}, func(o *Options) { o.now = time.Now })
	for range 2 { // each is measured once, in order
		if r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m")); r.status != 200 {
			t.Fatalf("status %d", r.status)
		}
	}
	if slow.calls.Load() != 1 || quick.calls.Load() != 1 {
		t.Fatalf("calls slow %d, quick %d", slow.calls.Load(), quick.calls.Load())
	}
	for range 5 {
		e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	}
	if slow.calls.Load() != 1 || quick.calls.Load() != 6 {
		t.Errorf("calls slow %d, quick %d", slow.calls.Load(), quick.calls.Load())
	}
	list, ok := e.gw.RouteStatus("m")
	if !ok || len(list) != 2 || list[0].Samples != 1 || list[1].Samples != 6 || *list[0].TTFTMillis < 50 || !list[1].Available {
		t.Errorf("status %+v %d", list, *list[0].TTFTMillis)
	}
	if _, ok := e.gw.RouteStatus("nope"); ok {
		t.Error("status of no route")
	}
}
