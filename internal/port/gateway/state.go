package gateway

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/weir/internal/adapter/provider"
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
}

// Upstream is a provider ready to send to.
type Upstream struct {
	upstream.Provider
	Endpoints map[string]provider.Endpoint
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

	models map[string]routing.Model // the admin's model settings, by lower-case name
	// Problems lists configuration that the gateway ignores, such as a
	// route target that names no provider.
	Problems []string
}

// Clients returns the HTTP client for a proxy URL, empty for the
// environment's proxy settings.
type Clients func(proxy string) (*http.Client, error)

// Build makes a snapshot of d. A provider whose endpoints do not resolve
// and a target that names no provider are left out and reported in
// Problems; they do not fail the build.
func Build(d Data, clients Clients) *State {
	s := &State{accounts: d.Accounts,
		upstreams: map[string]*Upstream{},
		routes:    map[string]*routing.Route{},
		members:   map[uuid.UUID]access.Member{},
		projects:  map[uuid.UUID]access.Project{},

		models: map[string]routing.Model{},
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
		endpoints, err := provider.Endpoints(&p)
		if err != nil {
			s.Problems = append(s.Problems, fmt.Sprintf("provider %s: %v", p.Name, err))
			continue
		}
		client, err := clients(p.Proxy)
		if err != nil {
			s.Problems = append(s.Problems, fmt.Sprintf("provider %s: proxy: %v", p.Name, err))
			continue
		}
		s.upstreams[strings.ToLower(p.Name)] = &Upstream{Provider: p, Endpoints: endpoints, Client: client, Pool: p.Pool()}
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

// kindOf is the kind of the first route that sends a provider a model,
// chat when none does.
func (s *State) kindOf(provider, model string) string {
	for _, rt := range s.Routes() {
		for _, t := range rt.Targets {
			if strings.EqualFold(t.Provider, provider) && t.Model == model && !rt.Is(routing.KindChat) {
				return rt.Kind
			}
		}
	}
	return routing.KindChat
}

// leaves returns the provider targets of a route in its order, those of
// its nested routes in their place.
func (s *State) leaves(rt *routing.Route) []routing.Target {
	var out []routing.Target
	seen := map[string]bool{}
	for _, c := range expand(s, rt, func(up *Upstream, t routing.Target) (provider.Endpoint, bool) { return provider.Endpoint{}, true }) {
		if id := c.targetID(); !seen[id] {
			seen[id] = true
			out = append(out, c.target)
		}
	}
	return out
}

// Routes returns the routes by name.
func (s *State) Routes() []*routing.Route { return s.routeList }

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

// UnpricedTarget is a route target whose model has no price of its own.
type UnpricedTarget = routes.UnpricedTarget

// Unpriced lists the targets of the served routes whose models no price
// source prices, at t.
func (g *Gateway) Unpriced(t time.Time) []UnpricedTarget {
	var out []UnpricedTarget
	st := g.State()
	for _, rt := range st.Routes() {
		for _, tg := range rt.Targets {
			if tg.Route != "" {
				continue // its route lists its targets
			}
			up, ok := st.Upstream(tg.Provider)
			if !ok {
				continue
			}
			if _, found, fallback := g.o.Prices.Resolve(tg.Model, up.Preset, t); !found || fallback {
				out = append(out, UnpricedTarget{Route: rt.Name, Provider: up.Name, Model: tg.Model, Fallback: fallback})
			}
		}
	}
	return out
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

// selectAccount narrows private routes before ranking or failover. Multi-account
// routing requires an explicit choice by the caller for this request.
func (s *State) selectAccount(rt *routing.Route, choice string) (*routing.Route, bool) {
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

// MemberName returns a member's name in the served snapshot, or its ID
// when unknown.
func (g *Gateway) MemberName(id uuid.UUID) string { return g.State().MemberName(id) }

// SubjectName names the member or project of a budget subject in the
// served snapshot.
func (g *Gateway) SubjectName(subject string) string { return g.State().SubjectName(subject) }

// Served counts the routes the gateway serves and lists the problems of
// the configuration it serves.
func (g *Gateway) Served() (routes int, problems []string) {
	st := g.State()
	return len(st.Routes()), st.Problems
}
