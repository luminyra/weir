package inference

import (
	"log/slog"
	"slices"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/luminyra/resil"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// RouterOptions configure a [Router].
type RouterOptions struct {
	// Prices prices models; nil prices none.
	Prices Prices
	// Catalog holds the synced model metadata, whose context windows and
	// output limits apply where the admin set none; nil knows none.
	Catalog Catalog
	// Quota reads the quotas of providers that have a quota source; nil
	// reads none.
	Quota QuotaReader
	// Outlier ejects failing providers.
	Outlier resil.OutlierConfig[string]
	// MaxSessions bounds the sessions of auto sticky routes remembered in
	// this process. Zero means 100000.
	MaxSessions int
	// Sessions shares the sessions of auto sticky routes with other
	// instances; nil keeps them in this process.
	Sessions AffinityStore
	// Tracer records the quota reads; nil records none.
	Tracer trace.Tracer
	Logger *slog.Logger
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

// Router is the runtime view of routing that every model API shares: the
// snapshot of the configuration served, which targets and credentials
// may take requests, how fast they answered, what their quotas have
// left, and which target last served each session. It is safe for
// concurrent use.
type Router struct {
	o        RouterOptions
	state    atomic.Pointer[State]
	health   *Health
	affinity *Affinity
	observed observedQuotas
}

// NewRouter returns a router serving st.
func NewRouter(st *State, o RouterOptions) (*Router, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Prices == nil {
		o.Prices = noPrices{}
	}
	if o.Tracer == nil {
		o.Tracer = noop.NewTracerProvider().Tracer("")
	}
	h, err := newHealth(o.Outlier, o.Now)
	if err != nil {
		return nil, err
	}
	r := &Router{o: o, health: h, affinity: newAffinity(o.MaxSessions, o.Sessions, o.Logger)}
	r.state.Store(st)
	return r, nil
}

// Apply switches to a new snapshot. Requests in flight keep the old one.
func (r *Router) Apply(st *State) {
	r.state.Store(st)
	r.health.Reset()
	active := make(map[uuid.UUID]bool)
	for _, up := range st.upstreams {
		for _, c := range Credentials(up, routing.Target{}, upstream.Endpoint{}) {
			active[quotaKey(c)] = true
		}
	}
	q := r.health.quotas
	q.mu.Lock()
	q.active = active
	for id := range q.m {
		if !active[id] {
			delete(q.m, id)
		}
	}
	q.mu.Unlock()
}

// State returns the current snapshot.
func (r *Router) State() *State { return r.state.Load() }

// Health returns what the router knows of its targets' health.
func (r *Router) Health() *Health { return r.health }

// Affinity returns the sessions of auto sticky routes.
func (r *Router) Affinity() *Affinity { return r.affinity }

// Price returns the price of an upstream model of a provider preset at a
// time; see [Prices].
func (r *Router) Price(model, preset string, at time.Time) (price toll.Price, found, fallback bool) {
	return r.o.Prices.Resolve(model, preset, at)
}

// Priced keeps the candidates a budget can hold: those with a price, when
// a budget limits the request. enforced says whether budgets are
// enforced at all.
func (r *Router) Priced(enforced bool, budgets []budget.Budget, cands []Candidate, at time.Time) []Candidate {
	if !enforced || !slices.ContainsFunc(budgets, func(b budget.Budget) bool { return len(b.Limits) > 0 }) {
		return cands
	}
	return slices.DeleteFunc(cands, func(c Candidate) bool {
		_, found, _ := r.o.Prices.Resolve(c.Target.Model, c.Up.Preset, at)
		return !found
	})
}

// ApplyCooldowns takes cooldowns other instances recorded. A cooldown that
// ends sooner than the one in place changes nothing.
func (r *Router) ApplyCooldowns(cs ...upstream.Cooldown) {
	for _, c := range cs {
		if c.Clear {
			r.health.Clear(c.Target)
			continue
		}
		r.health.Cool(c.Target, Cooling{Until: c.Until, RateLimit: c.RateLimit, Unpaid: c.Unpaid})
	}
}

// UnpricedTarget is a route target whose model has no full price of its own.
type UnpricedTarget = routes.UnpricedTarget

// Unpriced lists the targets of the served routes whose models no price
// source prices in full, or for some requests alone, at t.
func (r *Router) Unpriced(t time.Time) []UnpricedTarget {
	var out []UnpricedTarget
	st := r.State()
	for _, rt := range st.Routes() {
		for _, tg := range rt.Targets {
			if tg.Route != "" {
				continue // its route lists its targets
			}
			up, ok := st.Upstream(tg.Provider)
			if !ok {
				continue
			}
			price, found, fallback := r.o.Prices.Resolve(tg.Model, up.Preset, t)
			full := WaysOf(rt.Kind).Covered(price, found)
			refused, narrow := NarrowWays(rt.Kind)
			switch {
			case !full:
				refused = RefusedAll
			case narrow == nil || narrow.Covered(price, found) || refused == RefusedSearch && !searches(up, rt, tg.Model):
				refused = ""
			}
			if refused != "" || fallback {
				out = append(out, UnpricedTarget{Route: rt.Name, Provider: up.Name, Model: tg.Model, Fallback: fallback, Partial: found && !full, Refused: refused})
			}
		}
	}
	return out
}

// searches reports whether a target takes any request to search the web, in
// whichever API, and passes it on, or searches unasked.
func searches(up *Upstream, rt *routing.Route, model string) bool {
	if _, chat := up.Endpoints[upstream.DialectOpenAI]; chat && upstream.AlwaysSearches(model) {
		return true
	}
	for _, client := range []string{upstream.DialectOpenAI, upstream.DialectResponses, upstream.DialectAnthropic, upstream.DialectGemini} {
		for _, extension := range []bool{false, true} {
			r, why := upstream.ResolveWebSearch(&up.Provider, up.Endpoints, client, model, rt.WebSearch, false, extension)
			if why == "" && r.Mode != upstream.WebSearchOff {
				return true
			}
		}
	}
	return false
}

// TargetStatus is what one instance knows of a route's target with one of
// its provider's credentials.
type TargetStatus = routes.TargetStatus

// RouteStatus returns the status of each target and credential of a
// route, by name, as this instance sees it.
func (r *Router) RouteStatus(name string) ([]TargetStatus, bool) {
	st := r.State()
	rt, ok := st.Route(name, true)
	if !ok {
		return nil, false
	}
	out := []TargetStatus{}
	for _, c := range Expand(st, rt, anyEndpoint) {
		s := r.targetStatus(c)
		for _, h := range c.path {
			if h.route != "" {
				s.Via = append(s.Via, h.route)
			}
		}
		out = append(out, s)
	}
	return out, true
}

func (r *Router) targetStatus(c Candidate) TargetStatus {
	s := TargetStatus{Provider: c.Up.Name, Model: c.Target.Model, Credential: c.Label(), Priority: c.Target.Priority, Weight: c.Target.Weight}
	ok, until, rl, reason := r.health.availability(c)
	s.Available, s.UnavailableReason = ok, reason
	if !until.IsZero() {
		s.CoolingUntil, s.RateLimited = &until, rl
	}
	if sp, ok := r.health.speeds.get(c.ID()); ok {
		ms := int64(sp.TTFT * 1000)
		at := sp.At
		s.TTFTMillis, s.TokensPerSecond, s.Samples, s.MeasuredAt = &ms, sp.TPS, sp.Samples, &at
	}
	return s
}

// MemberName returns a member's name in the served snapshot, or its ID
// when unknown.
func (r *Router) MemberName(id uuid.UUID) string { return r.State().MemberName(id) }

// SubjectName names the member or project of a budget subject in the
// served snapshot.
func (r *Router) SubjectName(subject string) string { return r.State().SubjectName(subject) }

// Served counts the routes served and lists the problems of the
// configuration served.
func (r *Router) Served() (routes int, problems []string) {
	st := r.State()
	return len(st.Routes()), st.Problems
}
