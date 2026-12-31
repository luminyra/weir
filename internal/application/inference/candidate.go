package inference

import (
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Candidate is one target, with one of its provider's credentials, that
// can take a request.
type Candidate struct {
	Up       *Upstream
	Target   routing.Target
	Endpoint upstream.Endpoint
	// Cred is nil for a provider without credentials.
	Cred *upstream.Credential
	// Window and Output are the model's context window and output limit
	// in tokens, zero when unknown.
	Window, Output int
	// Reasons says that the model is known to reason.
	Reasons bool
	// Plain says that the model is known not to reason.
	Plain bool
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
	strategy         routing.Strategy
	// route names a nested route, empty for a target.
	route string
}

// routeKey keys a nested route member, apart from any target ID.
func routeKey(name string) string { return "\x00route:" + strings.ToLower(name) }

// TargetID names the target, provider and model, for stickiness and the
// cooldowns that keep out every credential, such as after an overload.
func (c Candidate) TargetID() string { return strings.ToLower(c.Up.Name) + "|" + c.Target.Model }

// ID names the target and the credential, for the cooldowns of one
// credential, such as after a rate limit, and a request's attempts.
func (c Candidate) ID() string {
	if c.Cred == nil {
		return c.TargetID()
	}
	return c.TargetID() + "|" + c.Cred.ID.String()
}

// Secret is the credential's secret, empty without one.
func (c Candidate) Secret() string {
	if c.Cred == nil {
		return ""
	}
	return c.Cred.Secret
}

// Label names the credential, empty without one.
func (c Candidate) Label() string {
	if c.Cred == nil {
		return ""
	}
	return c.Cred.Label
}

// SplitID reads a candidate or target ID: the provider, the model and
// the credential, if it names one.
func SplitID(id string) (prov, model string, cred uuid.UUID, ok bool) {
	prov, model, _ = strings.Cut(id, "|")
	if i := strings.LastIndexByte(model, '|'); i >= 0 {
		if u, err := uuid.Parse(model[i+1:]); err == nil {
			return prov, model[:i], u, true
		}
	}
	return prov, model, uuid.UUID{}, false
}

// Credentials returns the candidates of a target, one per credential of
// its provider, or one without a credential when the provider has none.
func Credentials(up *Upstream, t routing.Target, e upstream.Endpoint) []Candidate {
	if len(up.Pool) == 0 {
		return []Candidate{{Up: up, Target: t, Endpoint: e}}
	}
	out := make([]Candidate, len(up.Pool))
	for i := range up.Pool {
		out[i] = Candidate{Up: up, Target: t, Endpoint: e, Cred: &up.Pool[i]}
	}
	return out
}

// Expand lists the candidates of a route, in its order, each target with
// every credential of its provider, nested routes expanded in their
// place down to routing.MaxNesting levels. endpoint chooses a target's
// endpoint, or leaves the target out.
func Expand(st *State, rt *routing.Route, endpoint func(up *Upstream, t routing.Target) (upstream.Endpoint, bool)) []Candidate {
	var out []Candidate
	var walk func(rt *routing.Route, prefix []hop, depth int)
	walk = func(rt *routing.Route, prefix []hop, depth int) {
		for _, t := range rt.Targets {
			h := hop{priority: t.Priority, weight: t.Weight, strategy: rt.Strategy}
			if t.Route != "" {
				inner, ok := st.routes[strings.ToLower(t.Route)]
				if !ok || depth >= routing.MaxNesting || !inner.Is(kindOr(rt)) {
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
			for _, c := range Credentials(up, t, e) {
				c.path = path
				out = append(out, c)
			}
		}
	}
	walk(rt, nil, 0)
	return out
}

func kindOr(rt *routing.Route) string {
	if rt.Kind == "" {
		return routing.KindChat
	}
	return rt.Kind
}

// candidates lists the targets of a route that speak a dialect the
// request can be sent in, in the route's order, each with every
// credential of its provider.
func Candidates(st *State, rt *routing.Route, client string, stateful bool) []Candidate {
	return Expand(st, rt, func(up *Upstream, t routing.Target) (upstream.Endpoint, bool) {
		if up.Preset == upstream.PresetCodex || upstream.BrowserLinked(up.Preset) {
			return upstream.Endpoint{}, false
		}
		return upstream.Choose(up.Endpoints, client, t.Model, stateful)
	})
}

// Rewrite returns how a candidate's requests change: by the rules of the
// route the client asked for, then of each nested route on the way to the
// target, then of its provider, starting from autoCache.
func (s *State) Rewrite(top *routing.Route, c Candidate, autoCache bool) rewrite.Plan {
	lists := make([][]rewrite.Rule, 0, len(c.path)+2)
	if top != nil {
		lists = append(lists, top.Rewrite)
	}
	for _, h := range c.path {
		if h.route == "" {
			continue
		}
		if r, ok := s.routes[strings.ToLower(h.route)]; ok {
			lists = append(lists, r.Rewrite)
		}
	}
	lists = append(lists, c.Up.Rewrite)
	return rewrite.For(autoCache, c.Endpoint.Dialect, c.Target.Model, lists...)
}
