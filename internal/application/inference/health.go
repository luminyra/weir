package inference

import (
	"cmp"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/resil"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Health tracks which targets and credentials may take requests: those
// cooling down after a rate limit or an overload, credentials and
// providers turned off, and providers ejected for failing.
type Health struct {
	mu        sync.Mutex
	cools     map[string]Cooling // by target or candidate id
	off       map[string]bool    // providers disabled since the last snapshot, by lower-case name
	offCreds  map[uuid.UUID]bool // credentials disabled since the last snapshot
	outlier   *resil.OutlierDetector[string]
	ejections *sync.Map
	speeds    *speeds
	quotas    *quotas
	spends    *spends
	now       func() time.Time
}

// Cooling is a cooldown: until when, and whether for a rate limit or
// because the vendor wants the account paid for.
type Cooling struct {
	Until     time.Time
	RateLimit bool
	Unpaid    bool
}

func newHealth(cfg resil.OutlierConfig[string], now func() time.Time) (*Health, error) {
	// Keep the deadline for Retry-After. The detector still owns eligibility.
	deadlines := new(sync.Map)
	onEject := cfg.OnEject
	cfg.OnEject = func(key string, d time.Duration) {
		deadlines.Store(key, now().Add(d))
		if onEject != nil {
			onEject(key, d)
		}
	}
	d, err := resil.NewOutlierDetector(cfg)
	if err != nil {
		return nil, err
	}
	return &Health{cools: map[string]Cooling{}, off: map[string]bool{}, offCreds: map[uuid.UUID]bool{}, outlier: d, ejections: deadlines, speeds: newSpeeds(), quotas: &quotas{m: map[uuid.UUID]upstream.Quota{}},
		spends: &spends{m: map[uuid.UUID]capSpend{}}, now: now}, nil
}

// Available reports whether c may take a request, and when not because it
// cools down, until when and whether only for rate limits.
func (h *Health) Available(c Candidate) (ok bool, until time.Time, rateLimit bool) {
	ok, until, rateLimit, _ = h.availability(c)
	return
}

func (h *Health) availability(c Candidate) (ok bool, until time.Time, rateLimit bool, reason string) {
	if c.Up.Disabled || c.Cred != nil && c.Cred.Disabled {
		return false, time.Time{}, false, "disabled"
	}
	if c.Up.ProxyDown {
		// Its pool proxy is down: waiting on it would only time out,
		// and going around it would leave from the wrong address.
		return false, time.Time{}, false, "proxy_down"
	}
	h.mu.Lock()
	if h.off[strings.ToLower(c.Up.Name)] || c.Cred != nil && h.offCreds[c.Cred.ID] {
		h.mu.Unlock()
		return false, time.Time{}, false, "disabled"
	}
	cooled, rateLimit, unpaid := false, true, false
	ids := []string{c.TargetID()}
	if c.Cred != nil {
		ids = append(ids, c.ID())
	}
	now := h.now()
	for _, id := range ids {
		cl, ok := h.cools[id]
		if !ok {
			continue
		}
		if !now.Before(cl.Until) {
			delete(h.cools, id)
			continue
		}
		cooled = true
		if cl.Until.After(until) {
			until = cl.Until
		}
		rateLimit = rateLimit && cl.RateLimit
		unpaid = unpaid || cl.Unpaid
	}
	h.mu.Unlock()
	if spent, rest := h.exhausted(c, now); spent {
		// A used-up allowance waits for its renewal like a rate limit;
		// one whose renewal is unknown waits for the next read.
		if !rest.IsZero() && (!cooled || rest.After(until)) {
			return false, rest, rateLimit || !cooled, "quota_exhausted"
		}
		return false, until, cooled && rateLimit, "quota_exhausted"
	}
	if capped, rest := h.capped(c, now); capped {
		// A credential at its spend cap waits for its window to renew
		// like a rate limit.
		if !cooled || rest.After(until) {
			return false, rest, rateLimit || !cooled, "credential_spend_cap"
		}
		return false, until, rateLimit, "credential_spend_cap"
	}
	if cooled {
		reason := "cooldown"
		switch {
		case unpaid:
			reason = OutOfCredit
		case rateLimit:
			reason = "rate_limit_cooldown"
		}
		return false, until, rateLimit, reason
	}
	if h.outlier.Ejected(strings.ToLower(c.Up.Name)) {
		v, _ := h.ejections.Load(strings.ToLower(c.Up.Name))
		end, _ := v.(time.Time)
		return false, end, false, "outlier_ejected"
	}
	return true, time.Time{}, false, ""
}

// OutOfCredit is why a candidate is skipped whose vendor answered 402: the
// account has no credit left for the model, or no billing.
const OutOfCredit = "out_of_credit"

// Cooldown keeps c's credential out for d, or with wide every credential
// of c's target, for the reason why gives, and returns the id it cooled and
// until when.
func (h *Health) Cooldown(c Candidate, d time.Duration, why Cooling, wide bool) (string, time.Time) {
	id := c.ID()
	if wide {
		id = c.TargetID()
	}
	why.Until = h.now().Add(d)
	h.Cool(id, why)
	return id, why.Until
}

// Cool keeps the target or candidate with the id out until a time, unless
// it already is for longer.
func (h *Health) Cool(id string, c Cooling) {
	if !c.Until.After(h.now()) {
		return
	}
	h.mu.Lock()
	if cur, ok := h.cools[id]; !ok || cur.Until.Before(c.Until) {
		h.cools[id] = c
	}
	h.mu.Unlock()
}

// Clear ends a cooldown.
func (h *Health) Clear(id string) {
	h.mu.Lock()
	delete(h.cools, id)
	h.mu.Unlock()
}

// Cooling returns the cooldowns for a reason other than a rate limit,
// whose end the upstream did not announce, by id.
func (h *Health) Cooling() map[string]time.Time {
	now := h.now()
	out := map[string]time.Time{}
	h.mu.Lock()
	for id, c := range h.cools {
		if !c.RateLimit && c.Until.After(now) {
			out[id] = c.Until
		}
	}
	h.mu.Unlock()
	return out
}

// CoolingAll returns every cooldown in force now, by id.
func (h *Health) CoolingAll() map[string]Cooling {
	now := h.now()
	out := map[string]Cooling{}
	h.mu.Lock()
	for id, c := range h.cools {
		if c.Until.After(now) {
			out[id] = c
		}
	}
	h.mu.Unlock()
	return out
}

// IsOff reports whether this process turned a provider off since the last
// snapshot.
func (h *Health) IsOff(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.off[strings.ToLower(name)]
}

// Disable keeps a provider out until the next snapshot says otherwise.
func (h *Health) Disable(name string) {
	h.mu.Lock()
	h.off[strings.ToLower(name)] = true
	h.mu.Unlock()
}

// Enable forgets that this process turned a provider off.
func (h *Health) Enable(name string) {
	h.mu.Lock()
	delete(h.off, strings.ToLower(name))
	h.mu.Unlock()
}

// IsCredOff reports whether this process turned a credential off since
// the last snapshot.
func (h *Health) IsCredOff(id uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.offCreds[id]
}

// DisableCred keeps a credential out until the next snapshot says
// otherwise.
func (h *Health) DisableCred(id uuid.UUID) {
	h.mu.Lock()
	h.offCreds[id] = true
	h.mu.Unlock()
}

// EnableCred forgets that this process turned a credential off.
func (h *Health) EnableCred(id uuid.UUID) {
	h.mu.Lock()
	delete(h.offCreds, id)
	h.mu.Unlock()
}

// Reset forgets the providers and credentials disabled in this process,
// when a new snapshot carries their state.
func (h *Health) Reset() {
	h.mu.Lock()
	clear(h.off)
	clear(h.offCreds)
	now := h.now()
	for id, c := range h.cools {
		if !c.Until.After(now) {
			delete(h.cools, id)
		}
	}
	h.mu.Unlock()
	h.speeds.prune(now.Add(-speedForget))
}

func (h *Health) Success(c Candidate) { h.outlier.Success(strings.ToLower(c.Up.Name)) }
func (h *Health) Failure(c Candidate) { h.outlier.Failure(strings.ToLower(c.Up.Name)) }

// Unavailable says why no candidate was left: the earliest known retry time.
// RateLimit is set only when all remaining candidates are rate limited, and
// Unpaid only when all of them are out of credit.
type Unavailable struct {
	RetryAt   time.Time
	RateLimit bool
	Unpaid    bool
}

// Pick chooses a candidate not yet tried: at each level of the route,
// from the one the client asked for down through nested routes, a member
// by that route's strategy, until a target; then one of its credentials.
// strategy is the route's, for candidates without a path. A non-empty
// seed, the session of a sticky route, chooses by rendezvous hashing
// instead, so every instance sends a session to the same target and
// credential, and only the sessions of one that leaves move. A usable
// candidate whose id is prefer, the one whose prompt cache is warm for
// the session, goes before any choice. unavailable, when not nil, is told
// each candidate that is not usable and why.
func (h *Health) Pick(cands []Candidate, strategy routing.Strategy, tried map[string]bool, seed, prefer string, rnd func(int) int, loads map[uuid.UUID]CredentialLoad, unavailable func(Candidate, string)) (Candidate, bool, Unavailable) {
	var why Unavailable
	why.RateLimit, why.Unpaid = true, true
	usable := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if tried[c.ID()] {
			continue
		}
		ok, until, rl, cause := h.availability(c)
		if !ok {
			if unavailable != nil {
				unavailable(c, cause)
			}
			if !rl {
				why.RateLimit = false
			}
			if cause != OutOfCredit {
				why.Unpaid = false
			}
			if !until.IsZero() && (why.RetryAt.IsZero() || until.Before(why.RetryAt)) {
				why.RetryAt = until
			}
			continue
		}
		usable = append(usable, c)
	}
	if len(usable) == 0 {
		if why.RetryAt.IsZero() {
			why.RateLimit, why.Unpaid = false, false
		}
		return Candidate{}, false, why
	}
	if prefer != "" {
		if i := slices.IndexFunc(usable, func(c Candidate) bool { return c.ID() == prefer }); i >= 0 {
			return usable[i], true, Unavailable{}
		}
	}
	return h.choose(usable, strategy, 0, seed, rnd, loads), true, Unavailable{}
}

// member is c's member of the route at a level of its path.
func (c Candidate) member(level int, strategy routing.Strategy) hop {
	if level < len(c.path) {
		return c.path[level]
	}
	return hop{key: c.TargetID(), priority: c.Target.Priority, weight: c.Target.Weight, strategy: strategy}
}

// leaf reports whether a candidate's member at a level is its target.
func (c Candidate) leaf(level int) bool { return level >= len(c.path)-1 }

// choose picks among usable candidates at a level of their paths.
func (h *Health) choose(usable []Candidate, strategy routing.Strategy, level int, seed string, rnd func(int) int, loads map[uuid.UUID]CredentialLoad) Candidate {
	strategy = cmp.Or(usable[0].member(level, strategy).strategy, routing.StrategyPriority)
	if strategy == routing.StrategyPriority {
		top := usable[0].member(level, strategy).priority
		for _, c := range usable[1:] {
			top = max(top, c.member(level, strategy).priority)
		}
		usable = slices.DeleteFunc(slices.Clone(usable), func(c Candidate) bool { return c.member(level, strategy).priority != top })
	}
	// The members, in order, each with its usable candidates.
	var keys []string
	byKey := map[string][]Candidate{}
	for _, c := range usable {
		k := c.member(level, strategy).key
		if _, ok := byKey[k]; !ok {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], c)
	}
	weight := func(i int) int { return max(byKey[keys[i]][0].member(level, strategy).weight, 1) }
	now := h.now()
	var group []Candidate
	switch {
	case seed != "":
		group = byKey[keys[rendezvous(len(keys), seed, func(i int) string { return keys[i] }, weight)]]
	case strategy == routing.StrategyFastest:
		group = byKey[keys[h.speeds.fastest(len(keys), func(i int) (Speed, bool) { return h.speeds.best(byKey[keys[i]], now) }, now, rnd)]]
	case strategy == routing.StrategyLeastLoaded:
		group = byKey[keys[leastLoaded(len(keys), func(i int) []Candidate { return byKey[keys[i]] },
			func(i int) (Speed, bool) { return h.speeds.best(byKey[keys[i]], now) }, loads, weight, now, rnd)]]
	case strategy == routing.StrategyQuota:
		group = byKey[keys[h.byQuota(len(keys), func(i int) []Candidate { return byKey[keys[i]] }, weight, now, rnd)]]
	default:
		group = byKey[keys[weighted(len(keys), weight, rnd)]]
	}
	if !group[0].leaf(level) {
		return h.choose(group, strategy, level+1, seed, rnd, loads)
	}
	if len(group) == 1 {
		return group[0]
	}
	credWeight := func(i int) int { return max(group[i].Cred.Weight, 1) }
	switch {
	case seed != "":
		return group[rendezvous(len(group), seed, func(i int) string { return group[i].Cred.ID.String() }, credWeight)]
	case strategy == routing.StrategyFastest:
		return group[h.speeds.fastest(len(group), func(i int) (Speed, bool) { return h.speeds.get(group[i].ID()) }, now, rnd)]
	case strategy == routing.StrategyLeastLoaded:
		return group[leastLoaded(len(group), func(i int) []Candidate { return group[i : i+1] },
			func(i int) (Speed, bool) { return h.speeds.get(group[i].ID()) }, loads, credWeight, now, rnd)]
	case strategy == routing.StrategyQuota:
		return group[h.byQuota(len(group), func(i int) []Candidate { return group[i : i+1] }, credWeight, now, rnd)]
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

// RandN returns a random number in [0, n).
func RandN(n int) int { return rand.IntN(n) }
