package pools

import (
	"context"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/weir/internal/domain/pool"
)

type Repository interface {
	Reader
	BootstrapPrivate(context.Context, access.Key, State) (State, error)
	ReplaceModels(context.Context, State) (int64, error)
	ReplaceMembership(context.Context, State, string) (int64, error)
}

type Commands struct{ Store Repository }

func (c Commands) Start(ctx context.Context, key access.Key, plan State) (State, error) {
	if err := plan.Members.Validate(plan.Models); err != nil {
		return State{}, err
	}
	if plan.Revision != 0 {
		return plan, nil
	}
	return c.Store.BootstrapPrivate(ctx, key, plan)
}

func (c Commands) Change(ctx context.Context, st State, provider, name string, add bool) (State, error) {
	next, err := st.Members.With(provider, name, add)
	if err != nil {
		return st, err
	}
	if len(next[provider]) == len(st.Members[provider]) {
		return st, nil
	}
	proposed := st
	proposed.Members = next
	proposed.Revision, err = c.Store.ReplaceMembership(ctx, proposed, provider)
	if err != nil {
		return st, err
	}
	return proposed, nil
}

type Quotas interface {
	LastReadings(context.Context, access.Member) ([]pool.Reading, error)
	SaveReading(context.Context, access.Member, pool.Reading) error
}

// SetModels replaces aliases. Adding a provider starts with an empty pool.
// Dropping a provider requires an explicit removal of all its memberships.
func (c Commands) SetModels(ctx context.Context, st State, models []string) (State, error) {
	if slices.Equal(st.Models, models) {
		return st, nil
	}
	proposed := st
	proposed.Models = slices.Clone(models)
	proposed.Members = pool.Selection{}
	for _, spec := range models {
		_, ref, _ := strings.Cut(spec, "=")
		id, _, _ := strings.Cut(ref, "/")
		proposed.Members[id] = st.Members[id]
	}
	if err := proposed.Members.Validate(models); err != nil {
		return st, err
	}
	for id, names := range st.Members {
		if _, keep := proposed.Members[id]; !keep && len(names) > 0 {
			return st, domain.Invalid("models", "remove the accounts of "+id+" before removing its last model")
		}
	}
	rev, err := c.Store.ReplaceModels(ctx, proposed)
	if err != nil {
		return st, err
	}
	proposed.Revision = rev
	return proposed, nil
}
