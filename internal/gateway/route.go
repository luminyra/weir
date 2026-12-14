package gateway

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/resil"
	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/provider"
)

// candidate is one target that can take a request.
type candidate struct {
	up       *Upstream
	target   core.Target
	endpoint provider.Endpoint
}

// id names the target for health and stickiness.
func (c candidate) id() string { return strings.ToLower(c.up.Name) + "|" + c.target.Model }

// candidates lists the targets of a route that speak a dialect the
// request can be sent in, in the route's order.
func candidates(st *State, rt *core.Route, client string, stateful bool) []candidate {
	out := make([]candidate, 0, len(rt.Targets))
	for _, t := range rt.Targets {
		up, ok := st.Upstream(t.Provider)
		if !ok {
			continue
		}
		e, ok := provider.Choose(up.Endpoints, client, t.Model, stateful)
		if !ok {
			continue
		}
		out = append(out, candidate{up: up, target: t, endpoint: e})
	}
	return out
}

// health tracks which targets may take requests: those cooling down after
// a rate limit or an overload, and providers ejected for failing.
type health struct {
	mu      sync.Mutex
	cools   map[string]cooling // by candidate id
	off     map[string]bool    // providers disabled since the last snapshot, by lower-case name
	outlier *resil.OutlierDetector[string]
	now     func() time.Time
}

type cooling struct {
	until     time.Time
	rateLimit bool
}

func newHealth(cfg resil.OutlierConfig[string], now func() time.Time) (*health, error) {
	d, err := resil.NewOutlierDetector(cfg)
	if err != nil {
		return nil, err
	}
	return &health{cools: map[string]cooling{}, off: map[string]bool{}, outlier: d, now: now}, nil
}

// available reports whether c may take a request, and when not because it
// cools down, until when.
func (h *health) available(c candidate) (ok bool, until time.Time, rateLimit bool) {
	if c.up.Disabled {
		return false, time.Time{}, false
	}
	h.mu.Lock()
	if h.off[strings.ToLower(c.up.Name)] {
		h.mu.Unlock()
		return false, time.Time{}, false
	}
	cl, cooled := h.cools[c.id()]
	if cooled && !h.now().Before(cl.until) {
		delete(h.cools, c.id())
		cooled = false
	}
	h.mu.Unlock()
	if cooled {
		return false, cl.until, cl.rateLimit
	}
	if h.outlier.Ejected(strings.ToLower(c.up.Name)) {
		return false, time.Time{}, false
	}
	return true, time.Time{}, false
}

// cooldown keeps c out for d, and returns until when.
func (h *health) cooldown(c candidate, d time.Duration, rateLimit bool) time.Time {
	until := h.now().Add(d)
	h.cool(c.id(), until, rateLimit)
	return until
}

// cool keeps the target with the id out until a time, unless it already
// is for longer.
func (h *health) cool(id string, until time.Time, rateLimit bool) {
	if !until.After(h.now()) {
		return
	}
	h.mu.Lock()
	if cur, ok := h.cools[id]; !ok || cur.until.Before(until) {
		h.cools[id] = cooling{until: until, rateLimit: rateLimit}
	}
	h.mu.Unlock()
}

// clear ends a target's cooldown.
func (h *health) clear(id string) {
	h.mu.Lock()
	delete(h.cools, id)
	h.mu.Unlock()
}

// cooling returns the targets cooling down for a reason other than a rate
// limit, whose end the upstream did not announce, by id.
func (h *health) cooling() map[string]time.Time {
	now := h.now()
	out := map[string]time.Time{}
	h.mu.Lock()
	for id, c := range h.cools {
		if !c.rateLimit && c.until.After(now) {
			out[id] = c.until
		}
	}
	h.mu.Unlock()
	return out
}

// coolingAll returns every target cooling down now, by id.
func (h *health) coolingAll() map[string]cooling {
	now := h.now()
	out := map[string]cooling{}
	h.mu.Lock()
	for id, c := range h.cools {
		if c.until.After(now) {
			out[id] = c
		}
	}
	h.mu.Unlock()
	return out
}

// isOff reports whether this process turned a provider off since the last
// snapshot.
func (h *health) isOff(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.off[strings.ToLower(name)]
}

// disable keeps a provider out until the next snapshot says otherwise.
func (h *health) disable(name string) {
	h.mu.Lock()
	h.off[strings.ToLower(name)] = true
	h.mu.Unlock()
}

// enable forgets that this process turned a provider off.
func (h *health) enable(name string) {
	h.mu.Lock()
	delete(h.off, strings.ToLower(name))
	h.mu.Unlock()
}

// reset forgets the providers disabled in this process, when a new
// snapshot carries their state.
func (h *health) reset() {
	h.mu.Lock()
	clear(h.off)
	h.mu.Unlock()
}

func (h *health) success(c candidate) { h.outlier.Success(strings.ToLower(c.up.Name)) }
func (h *health) failure(c candidate) { h.outlier.Failure(strings.ToLower(c.up.Name)) }

// unavailable says why no candidate was left: the earliest end of a rate
// limit cooldown, if every remaining candidate cools down for one.
type unavailable struct {
	retryAt   time.Time
	rateLimit bool
}

// pick chooses a candidate not yet tried. A non-empty seed, the session of
// a sticky route, chooses by rendezvous hashing instead of at random, so
// every instance sends a session to the same target, and only the sessions
// of a target that leaves move.
func (h *health) pick(cands []candidate, strategy core.Strategy, tried map[string]bool, seed string, rnd func(int) int) (candidate, bool, unavailable) {
	var why unavailable
	why.rateLimit = true
	usable := make([]candidate, 0, len(cands))
	for _, c := range cands {
		if tried[c.id()] {
			continue
		}
		ok, until, rl := h.available(c)
		if !ok {
			if !rl {
				why.rateLimit = false
			} else if why.retryAt.IsZero() || until.Before(why.retryAt) {
				why.retryAt = until
			}
			continue
		}
		usable = append(usable, c)
	}
	if len(usable) == 0 {
		if why.retryAt.IsZero() {
			why.rateLimit = false
		}
		return candidate{}, false, why
	}
	if strategy != core.StrategyWeighted {
		top := usable[0].target.Priority
		for _, c := range usable[1:] {
			top = max(top, c.target.Priority)
		}
		n := 0
		for _, c := range usable {
			if c.target.Priority == top {
				usable[n] = c
				n++
			}
		}
		usable = usable[:n]
	}
	if seed != "" {
		return rendezvous(usable, seed), true, unavailable{}
	}
	total := 0
	for _, c := range usable {
		total += weight(c)
	}
	r := rnd(total)
	for _, c := range usable {
		if r -= weight(c); r < 0 {
			return c, true, unavailable{}
		}
	}
	return usable[len(usable)-1], true, unavailable{}
}

func weight(c candidate) int { return max(c.target.Weight, 1) }

// rendezvous returns the candidate with the highest weighted random score
// for seed, -weight/ln(u) with u a hash of the seed and the candidate in
// (0, 1): each candidate wins a share of seeds in proportion to its weight.
func rendezvous(cands []candidate, seed string) candidate {
	best, top := 0, math.Inf(-1)
	for i, c := range cands {
		h := fnv.New64a()
		h.Write([]byte(seed))
		h.Write([]byte{0})
		h.Write([]byte(c.id()))
		u := (float64(mix64(h.Sum64())>>11) + 0.5) / (1 << 53)
		if s := -float64(weight(c)) / math.Log(u); s > top {
			best, top = i, s
		}
	}
	return cands[best]
}

// mix64 is the splitmix64 finalizer, which spreads FNV's weak low bits.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	return x ^ x>>31
}

func randN(n int) int { return rand.IntN(n) }

// resetAfter reads how long an upstream asks to wait after a rate limit,
// from Retry-After, Anthropic's anthropic-ratelimit-*-reset and OpenAI's
// x-ratelimit-reset-* headers. It prefers the resets of the limits that are
// exhausted. ok is false when no header says.
func resetAfter(h http.Header, now time.Time) (time.Duration, bool) {
	if v := h.Get("Retry-After"); v != "" {
		if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && s >= 0 {
			return time.Duration(s) * time.Second, true
		}
		if t, err := http.ParseTime(v); err == nil {
			return t.Sub(now), true
		}
	}
	var exhausted, any time.Duration
	note := func(d time.Duration, out bool) {
		if d <= 0 {
			return
		}
		if out && (exhausted == 0 || d > exhausted) {
			exhausted = d
		}
		if any == 0 || d < any {
			any = d
		}
	}
	for _, kind := range []string{"requests", "tokens", "input-tokens", "output-tokens"} {
		if v := h.Get("Anthropic-Ratelimit-" + kind + "-Reset"); v != "" {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				note(t.Sub(now), h.Get("Anthropic-Ratelimit-"+kind+"-Remaining") == "0")
			}
		}
		if v := h.Get("X-Ratelimit-Reset-" + kind); v != "" {
			if d, err := time.ParseDuration(v); err == nil {
				note(d, h.Get("X-Ratelimit-Remaining-"+kind) == "0")
			}
		}
	}
	switch {
	case exhausted > 0:
		return exhausted, true
	case any > 0:
		return any, true
	}
	return 0, false
}
