package safety

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/safety"
)

// UpdatePolicy applies Patch to the policy Ref names, by ID or name: word
// lists and detectors the patch sets are replaced, not merged. The patch
// may be applied more than once.
type UpdatePolicy struct {
	changes.Actor
	Ref   string
	Patch Patch
}

// Validate checks that there is a patch, and reads its fields before the
// transaction.
func (c UpdatePolicy) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type updatePolicy struct{ s *Policies }

func (h updatePolicy) Handle(ctx context.Context, in UpdatePolicy) (safety.Policy, error) {
	p, err := h.s.Get(ctx, in.Ref)
	if err != nil {
		return safety.Policy{}, err
	}
	present, err := in.Patch.Fields()
	if err != nil {
		return safety.Policy{}, err
	}
	if present["word_lists"] {
		p.WordLists = nil
	}
	if present["detectors"] {
		p.Detectors = nil
	}
	id, created := p.ID, p.CreatedAt
	if err := in.Patch.Apply(&p); err != nil {
		return safety.Policy{}, err
	}
	p.ID, p.CreatedAt = id, created
	if err := h.s.check(&p); err != nil {
		return safety.Policy{}, err
	}
	if err := h.s.Repo.UpdateSafetyPolicy(ctx, &p); err != nil {
		return safety.Policy{}, err
	}
	changes.Raise(ctx, in.By, "update", "safety_policy", p.ID.String(), detail(p))
	return p, nil
}
