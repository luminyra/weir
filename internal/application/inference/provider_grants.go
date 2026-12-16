package inference

import (
	"slices"

	"github.com/luminyra/weir/internal/domain/routing"
)

// AllowsRoute reports whether the application has access to a provider of the
// route, including its nested leaves. Model grants are checked separately.
func (p *Principal) AllowsRoute(st *State, rt *routing.Route) bool {
	if !p.Application.LimitsProviders() {
		return true
	}
	for _, target := range st.Leaves(rt) {
		if up, ok := st.Upstream(target.Provider); ok && p.Application.AllowsProvider(up.ID) {
			return true
		}
	}
	return false
}

// FilterProviders removes unauthorized targets before routing or failover.
// Candidates belong to this request and can be filtered in place.
func (p *Principal) FilterProviders(candidates []Candidate) []Candidate {
	if !p.Application.LimitsProviders() {
		return candidates
	}
	return slices.DeleteFunc(candidates, func(c Candidate) bool {
		return !p.Application.AllowsProvider(c.Up.ID)
	})
}
