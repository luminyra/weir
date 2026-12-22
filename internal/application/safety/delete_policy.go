package safety

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeletePolicy deletes the policy Ref names, by ID or name.
type DeletePolicy struct {
	changes.Actor
	Ref string
}

type deletePolicy struct{ s *Policies }

func (h deletePolicy) Handle(ctx context.Context, in DeletePolicy) (struct{}, error) {
	p, err := h.s.Get(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteSafetyPolicy(ctx, p.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "safety_policy", p.ID.String(), map[string]any{"name": p.Name})
	return struct{}{}, nil
}
