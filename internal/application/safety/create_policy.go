package safety

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/safety"
)

// CreatePolicy adds a content policy.
type CreatePolicy struct {
	changes.Actor
	Policy safety.Policy
}

// Validate checks the policy.
func (c CreatePolicy) Validate() error { return c.Policy.Validate() }

type createPolicy struct{ s *Policies }

func (h createPolicy) Handle(ctx context.Context, in CreatePolicy) (safety.Policy, error) {
	p := in.Policy
	if err := h.s.check(&p); err != nil {
		return safety.Policy{}, err
	}
	if err := h.s.Repo.CreateSafetyPolicy(ctx, &p); err != nil {
		return safety.Policy{}, err
	}
	changes.Raise(ctx, in.By, "create", "safety_policy", p.ID.String(), detail(p))
	return p, nil
}
