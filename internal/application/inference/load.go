package inference

import (
	"math"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/routing"
)

// CredentialLoad is a snapshot of the credential's shared capacity.
type CredentialLoad struct {
	InFlight int `db:"in_flight"`
	Limit    int `db:"capacity"`
}

// UsesLeastLoaded reports whether a route on this candidate's path ranks
// credentials by load.
func (c Candidate) UsesLeastLoaded() bool {
	for _, hop := range c.path {
		if hop.strategy == routing.StrategyLeastLoaded {
			return true
		}
	}
	return false
}

func bestLoad(group []Candidate, loads map[uuid.UUID]CredentialLoad) float64 {
	best := 2.0 // full credentials come after those without measurements
	for _, c := range group {
		if c.Cred == nil {
			best = min(best, 1)
			continue
		}
		load := loads[c.Cred.ID]
		switch {
		case load.Limit <= 0:
			best = min(best, 1)
		case load.InFlight < load.Limit:
			best = min(best, float64(load.InFlight)/float64(load.Limit))
		}
	}
	return best
}

// leastLoaded ranks by the best credential in each group. Equal load
// uses first-byte latency when all tied choices have recent samples.
func leastLoaded(n int, group func(int) []Candidate, speed func(int) (Speed, bool), loads map[uuid.UUID]CredentialLoad,
	weight func(int) int, now time.Time, rnd func(int) int) int {
	if len(loads) == 0 {
		return weighted(n, weight, rnd)
	}
	best, tied := math.Inf(1), make([]int, 0, n)
	for i := range n {
		rank := bestLoad(group(i), loads)
		if rank < best {
			best, tied = rank, tied[:0]
		}
		if rank == best {
			tied = append(tied, i)
		}
	}
	if len(tied) == 1 {
		return tied[0]
	}
	var fastest float64
	measured := true
	bestSpeed := make([]int, 0, len(tied))
	for _, i := range tied {
		s, ok := speed(i)
		if !ok || now.Sub(s.At) > speedStale {
			measured = false
			break
		}
		if len(bestSpeed) == 0 || s.TTFT < fastest {
			fastest, bestSpeed = s.TTFT, bestSpeed[:0]
		}
		if s.TTFT == fastest {
			bestSpeed = append(bestSpeed, i)
		}
	}
	if measured {
		tied = bestSpeed
	}
	return tied[weighted(len(tied), func(i int) int { return weight(tied[i]) }, rnd)]
}
