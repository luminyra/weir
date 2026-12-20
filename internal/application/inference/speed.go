package inference

import (
	"maps"
	"math"
	"sync"
	"time"
)

// The fastest strategy's measurements: an exponentially weighted moving
// average of each target's and each credential's time to first token and
// output speed, kept in this process.
const (
	// speedAlpha is the weight of a new sample in the averages.
	speedAlpha = 0.3
	// speedStale is how old a target's last sample may be before the
	// fastest strategy measures it again, as if it were untested.
	speedStale = 10 * time.Minute
	// speedExplore is one in how many requests of a fastest route go to
	// a random target rather than the fastest, to measure it again.
	speedExplore = 20
	// speedReference is the reply length, in output tokens, whose
	// expected time ranks targets: time to first token plus this many
	// tokens at the measured speed.
	speedReference = 256
	// minSpeedSpan is the shortest generation whose speed is measured;
	// shorter ones say little about the rate.
	minSpeedSpan = 100 * time.Millisecond
)

// Speed is what weir measured of one target or credential.
type Speed struct {
	// TTFT is the average time to the first token, in seconds.
	TTFT float64
	// TPS is the average output speed in tokens per second; zero until a
	// streamed reply measured it.
	TPS float64
	// Samples counts the requests measured.
	Samples int
	// At is when the last sample was taken.
	At time.Time
}

// score is the expected time of a reply of speedReference tokens, or the
// time to first token alone without withRate.
func (s Speed) score(withRate bool) float64 {
	if withRate && s.TPS > 0 {
		return s.TTFT + speedReference/s.TPS
	}
	return s.TTFT
}

// speeds holds the measurements by target ID and by candidate ID.
type speeds struct {
	mu sync.Mutex
	m  map[string]Speed
}

func newSpeeds() *speeds { return &speeds{m: map[string]Speed{}} }

// observe records a successful request of c: the time from sending it to
// its first token, and the output tokens written over gen after that,
// which measure the speed when gen is long enough.
func (s *speeds) observe(c Candidate, at time.Time, ttft time.Duration, output int64, gen time.Duration) {
	if ttft < 0 {
		return
	}
	tps := 0.0
	if output > 0 && gen >= minSpeedSpan {
		tps = float64(output) / gen.Seconds()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []string{c.TargetID()}
	if c.Cred != nil {
		ids = append(ids, c.ID())
	}
	for _, id := range ids {
		cur := s.m[id]
		cur.TTFT = ewma(cur.TTFT, ttft.Seconds(), cur.Samples == 0)
		if tps > 0 {
			cur.TPS = ewma(cur.TPS, tps, cur.TPS == 0)
		}
		cur.Samples++
		cur.At = at
		s.m[id] = cur
	}
}

func ewma(cur, sample float64, first bool) float64 {
	if first {
		return sample
	}
	return cur + speedAlpha*(sample-cur)
}

// get returns the measurement of a target or candidate ID.
func (s *speeds) get(id string) (Speed, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.m[id]
	return sp, ok
}

// fastest returns the index of the fastest of n choices, whose
// measurements get returns: a choice not measured, or not since speedStale, goes first so
// that it is measured; otherwise the lowest expected time wins, counting
// the output speed only when every choice has one. One request in
// speedExplore goes to a random choice instead, so that a slow target
// that recovered is noticed.
func (s *speeds) fastest(n int, get func(int) (Speed, bool), now time.Time, rnd func(int) int) int {
	if n <= 1 {
		return 0
	}
	if rnd(speedExplore) == speedExplore-1 {
		return rnd(n)
	}
	all := make([]Speed, n)
	withRate := true
	for i := range n {
		sp, ok := get(i)
		if !ok || now.Sub(sp.At) > speedStale {
			return i
		}
		all[i] = sp
		withRate = withRate && sp.TPS > 0
	}
	best, top := 0, math.Inf(1)
	for i, sp := range all {
		if sc := sp.score(withRate); sc < top {
			best, top = i, sc
		}
	}
	return best
}

// best is the measurement of a group of candidates, such as a target's
// credentials or a nested route's targets: that of their target measured
// lately with the shortest time to first token, if any.
func (s *speeds) best(cands []Candidate, now time.Time) (Speed, bool) {
	var out Speed
	found := false
	for _, c := range cands {
		sp, ok := s.get(c.TargetID())
		if !ok || now.Sub(sp.At) > speedStale {
			continue
		}
		if !found || sp.TTFT < out.TTFT {
			out, found = sp, true
		}
	}
	return out, found
}

// speedForget is how long a measurement is kept after its last sample:
// long past speedStale, so that status still shows it, but bounded, so
// that the IDs of direct calls, which any model name makes, do not pile up.
const speedForget = time.Hour

// prune forgets the measurements last taken before t.
func (s *speeds) prune(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.m, func(_ string, sp Speed) bool { return sp.At.Before(t) })
}

// snapshot copies the measurements, for metrics and status.
func (s *speeds) snapshot() map[string]Speed {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.m)
}

// Observe records a successful request of c: the time from sending it to
// its first token, and the output tokens written over gen after that.
func (h *Health) Observe(c Candidate, at time.Time, ttft time.Duration, output int64, gen time.Duration) {
	h.speeds.observe(c, at, ttft, output, gen)
}

// Speed returns the measurement of a target or candidate ID.
func (h *Health) Speed(id string) (Speed, bool) { return h.speeds.get(id) }

// Speeds copies the measurements by target and candidate ID.
func (h *Health) Speeds() map[string]Speed { return h.speeds.snapshot() }
