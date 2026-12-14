package gateway

import (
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
		e, ok := provider.Choose(up.Endpoints, client, stateful)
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
	cool    map[string]cooling // by candidate id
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
	return &health{cool: map[string]cooling{}, off: map[string]bool{}, outlier: d, now: now}, nil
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
	cl, cooled := h.cool[c.id()]
	if cooled && !h.now().Before(cl.until) {
		delete(h.cool, c.id())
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

// cooldown keeps c out for d.
func (h *health) cooldown(c candidate, d time.Duration, rateLimit bool) {
	until := h.now().Add(d)
	h.mu.Lock()
	if cur, ok := h.cool[c.id()]; !ok || cur.until.Before(until) {
		h.cool[c.id()] = cooling{until: until, rateLimit: rateLimit}
	}
	h.mu.Unlock()
}

// disable keeps a provider out until the next snapshot says otherwise.
func (h *health) disable(name string) {
	h.mu.Lock()
	h.off[strings.ToLower(name)] = true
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

// pick chooses a candidate not yet tried. preferred, when it is one of the
// usable candidates, wins.
func (h *health) pick(cands []candidate, strategy core.Strategy, tried map[string]bool, preferred string, rnd func(int) int) (candidate, bool, unavailable) {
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
		if c.id() == preferred {
			return c, true, unavailable{}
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
