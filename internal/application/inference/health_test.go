package inference

import (
	"strconv"
	"testing"

	"github.com/luminyra/weir/internal/domain/routing"
)

func TestRendezvous(t *testing.T) {
	cands := make([]Candidate, 4)
	for i := range cands {
		cands[i] = Candidate{Up: &Upstream{Name: "p" + strconv.Itoa(i)}, Target: routing.Target{Model: "m", Weight: 1}}
	}
	cands[3].Target.Weight = 3
	pick := func(cs []Candidate, seed string) Candidate {
		return cs[rendezvous(len(cs), seed, func(i int) string { return cs[i].TargetID() }, func(i int) int { return max(cs[i].Target.Weight, 1) })]
	}
	counts := map[string]int{}
	moved := 0
	for i := range 6000 {
		seed := "key|" + strconv.Itoa(i)
		got := pick(cands, seed)
		if again := pick(cands, seed); again.ID() != got.ID() {
			t.Fatal("not deterministic")
		}
		counts[got.ID()]++
		// Without p0, only p0's sessions move.
		if after := pick(cands[1:], seed); after.ID() != got.ID() {
			if got.ID() != "p0|m" {
				t.Fatalf("session of %s moved to %s", got.ID(), after.ID())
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
