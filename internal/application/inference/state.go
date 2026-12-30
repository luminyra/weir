package inference

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"uuid"

	appsafety "github.com/luminyra/weir/internal/application/safety"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/safety"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Data is what the gateway serves from, as the store holds it.
type Data struct {
	// Accounts maps private upstream names to the owner’s account references.
	Accounts  map[string]string
	Members   []access.Member
	Projects  []access.Project
	Providers []upstream.Provider
	Routes    []routing.Route
	Models    []routing.Model
	// Safety are the content policies that applications and routes name.
	Safety []safety.Policy
}

// Upstream is a provider ready to send to.
type Upstream struct {
	upstream.Provider
	Endpoints map[string]upstream.Endpoint
	Client    *http.Client
	// Pool holds the provider's credentials; it is empty for a provider
	// that sends none.
	Pool []upstream.Credential
}

// State is an immutable snapshot of the configuration the gateway serves.
type State struct {
	accounts  map[string]string
	upstreams map[string]*Upstream // by lower-case name
	routes    map[string]*routing.Route
	routeList []*routing.Route
	members   map[uuid.UUID]access.Member
	projects  map[uuid.UUID]access.Project

	safety map[uuid.UUID]*appsafety.Engine

	models map[string]routing.Model // the admin's model settings, by lower-case name
	// Problems lists configuration that the gateway ignores, such as a
	// route target that names no provider.
	Problems []string
}

// Clients returns the HTTP client for a proxy URL, empty for the
// environment's proxy settings.
type Clients func(proxy string) (*http.Client, error)

// Build makes a snapshot of d, resolving providers' endpoints with r. A
// provider whose endpoints do not resolve, a credential with a problem and a
// target that names no provider are left out and reported in Problems; they
// do not fail the build.
func Build(d Data, r Resolver, clients Clients) *State {
	s := &State{accounts: d.Accounts,
		upstreams: map[string]*Upstream{},
		routes:    map[string]*routing.Route{},
		members:   map[uuid.UUID]access.Member{},
		projects:  map[uuid.UUID]access.Project{},

		safety: map[uuid.UUID]*appsafety.Engine{},

		models: map[string]routing.Model{},
	}
	for _, p := range d.Safety {
		e, err := appsafety.Compile(p)
		if err != nil {
			// What uses it is refused, not served unchecked.
			s.Problems = append(s.Problems, fmt.Sprintf("content policy %s: %v; requests under it are refused", p.Name, err))
			continue
		}
		s.safety[p.ID] = e
	}
	for _, m := range d.Models {
		s.models[strings.ToLower(m.Name)] = m
	}
	for _, m := range d.Members {
		s.members[m.ID] = m
	}
	for _, p := range d.Projects {
		s.projects[p.ID] = p
	}

	for _, p := range d.Providers {
		endpoints, err := r.Endpoints(&p)
		if err != nil {
			s.Problems = append(s.Problems, fmt.Sprintf("provider %s: %v", p.Name, err))
			continue
		}
		client, err := clients(p.UpstreamProxy())
		if err != nil {
			s.Problems = append(s.Problems, fmt.Sprintf("provider %s: proxy: %v", p.Name, err))
			continue
		}
		pool := slices.Clone(p.Pool())
		for i, c := range pool {
			if c.Problem == "" {
				continue
			}
			// It stays in the pool, switched off: a provider whose pool is
			// empty takes requests without a credential.
			s.Problems = append(s.Problems, fmt.Sprintf("provider %s: credential %s is not used: %s", p.Name, c.Label, c.Problem))
			pool[i].Disabled, pool[i].DisabledReason, pool[i].DisabledBy = true, c.Problem, upstream.DisabledProblem
		}
		p.NoProbe = p.NoProbe || p.Preset == upstream.PresetCodex || p.Preset == upstream.PresetGrok || upstream.BrowserLinked(p.Preset)
		s.upstreams[strings.ToLower(p.Name)] = &Upstream{Provider: p, Endpoints: endpoints, Client: client, Pool: pool}
	}
	all := map[string]*routing.Route{}
	for i := range d.Routes {
		all[strings.ToLower(d.Routes[i].Name)] = &d.Routes[i]
	}
	for i := range d.Routes {
		r := d.Routes[i]
		if err := routing.Nesting(&r, all); err != nil {
			// What the admin API refuses, a database changed by hand may
			// still hold: such a route keeps only its provider targets.
			s.Problems = append(s.Problems, fmt.Sprintf("route %s: %v; its route targets are left out", r.Name, err))
			r.Targets = slices.DeleteFunc(slices.Clone(r.Targets), func(t routing.Target) bool { return t.Route != "" })
		}
		for _, t := range r.Targets {
			if t.Route != "" {
				continue
			}
			if _, ok := s.upstreams[strings.ToLower(t.Provider)]; !ok {
				s.Problems = append(s.Problems, fmt.Sprintf("route %s: target %s/%s names no usable provider", r.Name, t.Provider, t.Model))
			}
		}
		s.routes[strings.ToLower(r.Name)] = &r
		s.routeList = append(s.routeList, &r)
	}
	slices.SortFunc(s.routeList, func(a, b *routing.Route) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return s
}

// Upstream returns a provider by name.
func (s *State) Upstream(name string) (*Upstream, bool) {
	u, ok := s.upstreams[strings.ToLower(name)]
	return u, ok
}

// Route returns a route by name, or a route to one provider model when
// name is "<provider>/<model>" and direct is allowed.
func (s *State) Route(name string, direct bool) (*routing.Route, bool) {
	if r, ok := s.routes[strings.ToLower(name)]; ok {
		return r, true
	}
	if !direct {
		return nil, false
	}
	prov, model, ok := strings.Cut(name, "/")
	if !ok || model == "" {
		return nil, false
	}
	if _, ok := s.upstreams[strings.ToLower(prov)]; !ok {
		return nil, false
	}
	return &routing.Route{Name: name, Strategy: routing.StrategyPriority, Targets: []routing.Target{{Provider: prov, Model: model}}}, true
}

// RouteFor returns a route of a kind by name, as Route does; a direct
// route to a provider model takes the kind asked for.
func (s *State) RouteFor(name string, direct bool, kind string) (*routing.Route, bool) {
	if r, ok := s.routes[strings.ToLower(name)]; ok {
		return r, r.Is(kind)
	}
	rt, ok := s.Route(name, direct)
	if ok {
		rt.Kind = kind
	}
	return rt, ok
}

// KindOf is the kind of the first route that sends a provider a model,
// chat when none does.
func (s *State) KindOf(provider, model string) string {
	for _, rt := range s.Routes() {
		for _, t := range rt.Targets {
			if strings.EqualFold(t.Provider, provider) && t.Model == model && !rt.Is(routing.KindChat) {
				return rt.Kind
			}
		}
	}
	return routing.KindChat
}

// Leaves returns the provider targets of a route in its order, those of
// its nested routes in their place.
func (s *State) Leaves(rt *routing.Route) []routing.Target {
	var out []routing.Target
	seen := map[string]bool{}
	for _, c := range Expand(s, rt, anyEndpoint) {
		if id := c.TargetID(); !seen[id] {
			seen[id] = true
			out = append(out, c.Target)
		}
	}
	return out
}

// Routes returns the routes by name.
func (s *State) Routes() []*routing.Route { return s.routeList }

// Policies returns the content policies of an application's requests to a
// route, which may be nil: the application's, the route's and those of the routes nested in
// it, each once. It returns false when one of them cannot be applied.
func (s *State) Policies(application *uuid.UUID, rt *routing.Route) ([]*appsafety.Engine, bool) {
	var out []*appsafety.Engine
	ok := true
	seen := map[uuid.UUID]bool{}
	add := func(id *uuid.UUID) {
		if id == nil || seen[*id] {
			return
		}
		seen[*id] = true
		e := s.safety[*id]
		if e == nil {
			ok = false
			return
		}
		out = append(out, e)
	}
	add(application)
	var walk func(rt *routing.Route, depth int)
	walk = func(rt *routing.Route, depth int) {
		add(rt.SafetyPolicy)
		for _, t := range rt.Targets {
			if t.Route == "" || depth >= routing.MaxNesting {
				continue
			}
			if inner := s.routes[strings.ToLower(t.Route)]; inner != nil {
				walk(inner, depth+1)
			}
		}
	}
	if rt != nil {
		walk(rt, 0)
	}
	return out, ok
}

// Member returns a member by ID.
func (s *State) Member(id uuid.UUID) (access.Member, bool) {
	m, ok := s.members[id]
	return m, ok
}

// Project returns a project by ID.
func (s *State) Project(id uuid.UUID) (access.Project, bool) {
	p, ok := s.projects[id]
	return p, ok
}

// MemberName returns a member's name, or its ID when unknown.
func (s *State) MemberName(id uuid.UUID) string {
	if m, ok := s.members[id]; ok {
		return m.Name
	}
	return id.String()
}

// SubjectName names the member or project of a budget subject, empty for a
// key or an unknown one.
func (s *State) SubjectName(subject string) string {
	kind, ref, _ := strings.Cut(subject, ":")
	id, err := uuid.Parse(ref)
	if err != nil {
		return ""
	}
	switch kind {
	case spend.SubjectMember:
		return s.members[id].Name
	case spend.SubjectProject:
		return s.projects[id].Name
	}
	return ""
}

// SelectAccount narrows private routes before ranking or failover. Multi-account
// routing requires an explicit choice by the caller for this request.
func (s *State) SelectAccount(rt *routing.Route, choice string) (*routing.Route, bool) {
	if s.accounts == nil || choice == "pool" || (choice == "" && len(rt.Targets) == 1) {
		return rt, true
	}
	if choice != "" {
		for _, t := range rt.Targets {
			if s.accounts[t.Provider] == choice {
				single := *rt
				single.Targets = []routing.Target{t}
				return &single, true
			}
		}
	}
	return nil, false
}

// anyEndpoint takes every target, with no endpoint chosen.
func anyEndpoint(*Upstream, routing.Target) (upstream.Endpoint, bool) {
	return upstream.Endpoint{}, true
}

// Model returns the admin's settings of a model by name.
func (s *State) Model(name string) (routing.Model, bool) {
	m, ok := s.models[strings.ToLower(name)]
	return m, ok
}

// SortedUpstreams returns the providers by name.
func (s *State) SortedUpstreams() []*Upstream {
	out := make([]*Upstream, 0, len(s.upstreams))
	for _, up := range s.upstreams {
		out = append(out, up)
	}
	slices.SortFunc(out, func(a, b *Upstream) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}
