package budgets

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/spend"
)

// PutBudget replaces the limits of the subject Ref names, "kind:<id or
// name>". The limits may not be empty: delete the budget to remove it.
// The result names the subject; it carries no spending.
type PutBudget struct {
	changes.Actor
	Ref    string
	Limits []spend.Limit
}

type putBudget struct{ s *Service }

func (h putBudget) Handle(ctx context.Context, in PutBudget) (View, error) {
	subject, name, err := h.s.Subject(ctx, in.Ref)
	if err != nil {
		return View{}, err
	}
	b := spend.Budget{Subject: subject, Limits: in.Limits}
	if err := b.Validate(); err != nil {
		return View{}, err
	}
	if len(b.Limits) == 0 {
		return View{}, domain.Violation("limits must not be empty; delete the budget to remove it")
	}
	if err := h.s.Repo.PutBudget(ctx, &b); err != nil {
		return View{}, err
	}
	changes.Raise(ctx, in.By, "put", "budget", subject, map[string]any{"limits": b.Limits})
	return View{Subject: subject, Name: name, UpdatedAt: b.UpdatedAt}, nil
}
