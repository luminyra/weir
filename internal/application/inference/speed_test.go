package inference

import (
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
)

func TestSpeedsRankAndExplore(t *testing.T) {
	s := newSpeeds()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	ids := []string{"a", "b", "c"}
	key := func(i int) (Speed, bool) { return s.get(ids[i]) }
	zero := func(int) int { return 0 }
	if got := s.fastest(3, key, now, zero); got != 0 {
		t.Errorf("untested first: %d", got)
	}
	set := func(id string, ttft, tps float64, at time.Time) {
		s.mu.Lock()
		s.m[id] = Speed{TTFT: ttft, TPS: tps, Samples: 1, At: at}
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
	c := Candidate{Up: up, Target: routing.Target{Provider: "p", Model: "m"}}
	at := time.Now()
	s.observe(c, at, time.Second, 100, time.Second)
	s.observe(c, at, 2*time.Second, 100, 50*time.Millisecond) // too short to rate
	s.observe(c, at, -time.Second, 0, 0)                      // ignored
	sp, ok := s.get("p|m")
	if !ok || sp.Samples != 2 || sp.TTFT != 1.3 || sp.TPS != 100 {
		t.Errorf("speed %+v", sp)
	}
}

func TestSpeedsPrune(t *testing.T) {
	s := newSpeeds()
	up := &Upstream{}
	up.Name = "p"
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s.observe(Candidate{Up: up, Target: routing.Target{Provider: "p", Model: "old"}}, now.Add(-2*speedForget), time.Second, 0, 0)
	s.observe(Candidate{Up: up, Target: routing.Target{Provider: "p", Model: "new"}}, now.Add(-speedStale), time.Second, 0, 0)
	s.prune(now.Add(-speedForget))
	if _, ok := s.get("p|old"); ok {
		t.Error("kept a measurement past speedForget")
	}
	if _, ok := s.get("p|new"); !ok {
		t.Error("forgot a recent measurement")
	}
}
