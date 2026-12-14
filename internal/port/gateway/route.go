package gateway

import (
	"cmp"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/resil"
	"github.com/luminyra/weir/internal/domain/core"
	"github.com/luminyra/weir/internal/provider"
)

// candidate is one target, with one of its provider's credentials, that
// can take a request.
type candidate struct {
	up       *Upstream
	target   core.Target
	endpoint provider.Endpoint
	// cred is nil for a provider without credentials.
	cred *core.Credential
	// window and output are the model's context window and output limit
	// in tokens, zero when unknown.
	window, output int
	// path holds, from the route the client asked for down, the member
	// of each route that leads to the target: a nested route, then
	// perhaps another, and last the target itself.
	path []hop
}

// hop is one member of a route on a candidate's path: a target or a
// nested route, with its priority and weight in that route and the
// route's strategy.
type hop struct {
	key              string
	priority, weight int
	strategy         core.Strategy
	// route names a nested route, empty for a target.
	route string
}

// routeKey keys a nested route member, apart from any target ID.
func routeKey(name string) string { return "\x00route:" + strings.ToLower(name) }

// targetID names the target, provider and model, for stickiness and the
// cooldowns that keep out every credential, such as after an overload.
func (c candidate) targetID() string { return strings.ToLower(c.up.Name) + "|" + c.target.Model }

// id names the target and the credential, for the cooldowns of one
// credential, such as after a rate limit, and a request's attempts.
func (c candidate) id() string {
	if c.cred == nil {
		return c.targetID()
	}
	return c.targetID() + "|" + c.cred.ID.String()
}

// secret is the credential's secret, empty without one.
func (c candidate) secret() string {
	if c.cred == nil {
		return ""
	}
	return c.cred.Secret
}

// label names the credential, empty without one.
func (c candidate) label() string {
	if c.cred == nil {
		return ""
	}
	return c.cred.Label
}

// splitID reads a candidate or target id: the provider, the model and the
// credential, if it names one.
func splitID(id string) (prov, model string, cred uuid.UUID, ok bool) {
	prov, model, _ = strings.Cut(id, "|")
	if i := strings.LastIndexByte(model, '|'); i >= 0 {
		if u, err := uuid.Parse(model[i+1:]); err == nil {
			return prov, model[:i], u, true
		}
	}
	return prov, model, uuid.UUID{}, false
}

// credentials returns the candidates of a target, one per credential of
// its provider, or one without a credential when the provider has none.
func credentials(up *Upstream, t core.Target, e provider.Endpoint) []candidate {
	if len(up.Pool) == 0 {
		return []candidate{{up: up, target: t, endpoint: e}}
	}
	out := make([]candidate, len(up.Pool))
	for i := range up.Pool {
		out[i] = candidate{up: up, target: t, endpoint: e, cred: &up.Pool[i]}
	}
	return out
}

// expand lists the candidates of a route, in its order, each target with
// every credential of its provider, nested routes expanded in their
// place down to core.MaxNesting levels. endpoint chooses a target's
// endpoint, or leaves the target out.
func expand(st *State, rt *core.Route, endpoint func(up *Upstream, t core.Target) (provider.Endpoint, bool)) []candidate {
	var out []candidate
	var walk func(rt *core.Route, prefix []hop, depth int)
	walk = func(rt *core.Route, prefix []hop, depth int) {
		for _, t := range rt.Targets {
			h := hop{priority: t.Priority, weight: t.Weight, strategy: rt.Strategy}
			if t.Route != "" {
				inner, ok := st.routes[strings.ToLower(t.Route)]
				if !ok || depth >= core.MaxNesting || !inner.Is(kindOr(rt)) {
					continue
				}
				h.key, h.route = routeKey(inner.Name), inner.Name
				walk(inner, append(slices.Clip(prefix), h), depth+1)
				continue
			}
			up, ok := st.Upstream(t.Provider)
			if !ok {
				continue
			}
			e, ok := endpoint(up, t)
			if !ok {
				continue
			}
			h.key = strings.ToLower(up.Name) + "|" + t.Model
			path := append(slices.Clip(prefix), h)
			for _, c := range credentials(up, t, e) {
				c.path = path
				out = append(out, c)
			}
		}
	}
	walk(rt, nil, 0)
	return out
}

func kindOr(rt *core.Route) string {
	if rt.Kind == "" {
		return core.KindChat
	}
	return rt.Kind
}

// candidates lists the targets of a route that speak a dialect the
// request can be sent in, in the route's order, each with every
// credential of its provider.
func candidates(st *State, rt *core.Route, client string, stateful bool) []candidate {
	return expand(st, rt, func(up *Upstream, t core.Target) (provider.Endpoint, bool) {
		return provider.Choose(up.Endpoints, client, t.Model, stateful)
	})
}

// health tracks which targets and credentials may take requests: those
// cooling down after a rate limit or an overload, credentials and
// providers turned off, and providers ejected for failing.
type health struct {
	mu       sync.Mutex
	cools    map[string]cooling // by target or candidate id
	off      map[string]bool    // providers disabled since the last snapshot, by lower-case name
	offCreds map[uuid.UUID]bool // credentials disabled since the last snapshot
	outlier  *resil.OutlierDetector[string]
	speeds   *speeds
	quotas   *quotas
	now      func() time.Time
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
	return &health{cools: map[string]cooling{}, off: map[string]bool{}, offCreds: map[uuid.UUID]bool{}, outlier: d, speeds: newSpeeds(), quotas: &quotas{m: map[uuid.UUID]core.Quota{}}, now: now}, nil
}

// available reports whether c may take a request, and when not because it
// cools down, until when and whether only for rate limits.
func (h *health) available(c candidate) (ok bool, until time.Time, rateLimit bool) {
	if c.up.Disabled || c.cred != nil && c.cred.Disabled {
		return false, time.Time{}, false
	}
	h.mu.Lock()
	if h.off[strings.ToLower(c.up.Name)] || c.cred != nil && h.offCreds[c.cred.ID] {
		h.mu.Unlock()
		return false, time.Time{}, false
	}
	cooled, rateLimit := false, true
	ids := []string{c.targetID()}
	if c.cred != nil {
		ids = append(ids, c.id())
	}
	now := h.now()
	for _, id := range ids {
		cl, ok := h.cools[id]
		if !ok {
			continue
		}
		if !now.Before(cl.until) {
			delete(h.cools, id)
			continue
		}
		cooled = true
		if cl.until.After(until) {
			until = cl.until
		}
		rateLimit = rateLimit && cl.rateLimit
	}
	h.mu.Unlock()
	if spent, rest := h.exhausted(c, now); spent {
		// A used-up allowance waits for its renewal like a rate limit;
		// one whose renewal is unknown waits for the next read.
		if !rest.IsZero() && (!cooled || rest.After(until)) {
			return false, rest, rateLimit || !cooled
		}
		return false, until, cooled && rateLimit
	}
	if cooled {
		return false, until, rateLimit
	}
	if h.outlier.Ejected(strings.ToLower(c.up.Name)) {
		return false, time.Time{}, false
	}
	return true, time.Time{}, false
}

// cooldown keeps c's credential out for d, or with wide every credential
// of c's target, and returns the id it cooled and until when.
func (h *health) cooldown(c candidate, d time.Duration, rateLimit, wide bool) (string, time.Time) {
	id := c.id()
	if wide {
		id = c.targetID()
	}
	until := h.now().Add(d)
	h.cool(id, until, rateLimit)
	return id, until
}

// cool keeps the target or candidate with the id out until a time, unless
// it already is for longer.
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

// clear ends a cooldown.
func (h *health) clear(id string) {
	h.mu.Lock()
	delete(h.cools, id)
	h.mu.Unlock()
}

// cooling returns the cooldowns for a reason other than a rate limit,
// whose end the upstream did not announce, by id.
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

// coolingAll returns every cooldown in force now, by id.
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

// isCredOff reports whether this process turned a credential off since
// the last snapshot.
func (h *health) isCredOff(id uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.offCreds[id]
}

// disableCred keeps a credential out until the next snapshot says
// otherwise.
func (h *health) disableCred(id uuid.UUID) {
	h.mu.Lock()
	h.offCreds[id] = true
	h.mu.Unlock()
}

// enableCred forgets that this process turned a credential off.
func (h *health) enableCred(id uuid.UUID) {
	h.mu.Lock()
	delete(h.offCreds, id)
	h.mu.Unlock()
}

// reset forgets the providers and credentials disabled in this process,
// when a new snapshot carries their state.
func (h *health) reset() {
	h.mu.Lock()
	clear(h.off)
	clear(h.offCreds)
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

// pick chooses a candidate not yet tried: at each level of the route,
// from the one the client asked for down through nested routes, a member
// by that route's strategy, until a target; then one of its credentials.
// strategy is the route's, for candidates without a path. A non-empty
// seed, the session of a sticky route, chooses by rendezvous hashing
// instead, so every instance sends a session to the same target and
// credential, and only the sessions of one that leaves move. A usable
// candidate whose id is prefer, the one whose prompt cache is warm for
// the session, goes before any choice.
func (h *health) pick(cands []candidate, strategy core.Strategy, tried map[string]bool, seed, prefer string, rnd func(int) int) (candidate, bool, unavailable) {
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
	if prefer != "" {
		if i := slices.IndexFunc(usable, func(c candidate) bool { return c.id() == prefer }); i >= 0 {
			return usable[i], true, unavailable{}
		}
	}
	return h.choose(usable, strategy, 0, seed, rnd), true, unavailable{}
}

// member is c's member of the route at a level of its path.
func (c candidate) member(level int, strategy core.Strategy) hop {
	if level < len(c.path) {
		return c.path[level]
	}
	return hop{key: c.targetID(), priority: c.target.Priority, weight: c.target.Weight, strategy: strategy}
}

// leaf reports whether a candidate's member at a level is its target.
func (c candidate) leaf(level int) bool { return level >= len(c.path)-1 }

// choose picks among usable candidates at a level of their paths.
func (h *health) choose(usable []candidate, strategy core.Strategy, level int, seed string, rnd func(int) int) candidate {
	strategy = cmp.Or(usable[0].member(level, strategy).strategy, core.StrategyPriority)
	if strategy == core.StrategyPriority {
		top := usable[0].member(level, strategy).priority
		for _, c := range usable[1:] {
			top = max(top, c.member(level, strategy).priority)
		}
		usable = slices.DeleteFunc(slices.Clone(usable), func(c candidate) bool { return c.member(level, strategy).priority != top })
	}
	// The members, in order, each with its usable candidates.
	var keys []string
	byKey := map[string][]candidate{}
	for _, c := range usable {
		k := c.member(level, strategy).key
		if _, ok := byKey[k]; !ok {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], c)
	}
	weight := func(i int) int { return max(byKey[keys[i]][0].member(level, strategy).weight, 1) }
	now := h.now()
	var group []candidate
	switch {
	case seed != "":
		group = byKey[keys[rendezvous(len(keys), seed, func(i int) string { return keys[i] }, weight)]]
	case strategy == core.StrategyFastest:
		group = byKey[keys[h.speeds.fastest(len(keys), func(i int) (speed, bool) { return h.speeds.best(byKey[keys[i]], now) }, now, rnd)]]
	case strategy == core.StrategyQuota:
		group = byKey[keys[h.byQuota(len(keys), func(i int) []candidate { return byKey[keys[i]] }, weight, now, rnd)]]
	default:
		group = byKey[keys[weighted(len(keys), weight, rnd)]]
	}
	if !group[0].leaf(level) {
		return h.choose(group, strategy, level+1, seed, rnd)
	}
	if len(group) == 1 {
		return group[0]
	}
	credWeight := func(i int) int { return max(group[i].cred.Weight, 1) }
	switch {
	case seed != "":
		return group[rendezvous(len(group), seed, func(i int) string { return group[i].cred.ID.String() }, credWeight)]
	case strategy == core.StrategyFastest:
		return group[h.speeds.fastest(len(group), func(i int) (speed, bool) { return h.speeds.get(group[i].id()) }, now, rnd)]
	case strategy == core.StrategyQuota:
		return group[h.byQuota(len(group), func(i int) []candidate { return group[i : i+1] }, credWeight, now, rnd)]
	}
	return group[weighted(len(group), credWeight, rnd)]
}

// weighted returns one of n choices at random in proportion to weight.
func weighted(n int, weight func(int) int, rnd func(int) int) int {
	total := 0
	for i := range n {
		total += weight(i)
	}
	r := rnd(total)
	for i := range n {
		if r -= weight(i); r < 0 {
			return i
		}
	}
	return n - 1
}

// rendezvous returns the one of n choices with the highest weighted random
// score for seed, -weight/ln(u) with u a hash of the seed and the choice's
// key in (0, 1): each choice wins a share of seeds in proportion to its
// weight.
func rendezvous(n int, seed string, key func(int) string, weight func(int) int) int {
	best, top := 0, math.Inf(-1)
	for i := range n {
		h := fnv.New64a()
		h.Write([]byte(seed))
		h.Write([]byte{0})
		h.Write([]byte(key(i)))
		u := (float64(mix64(h.Sum64())>>11) + 0.5) / (1 << 53)
		if s := -float64(weight(i)) / math.Log(u); s > top {
			best, top = i, s
		}
	}
	return best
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
