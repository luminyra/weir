package budgets

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteBudget deletes the budget of the subject Ref names, "kind:<id or
// name>".
type DeleteBudget struct {
	changes.Actor
	Ref string
}

type deleteBudget struct{ s *Service }

func (h deleteBudget) Handle(ctx context.Context, in DeleteBudget) (struct{}, error) {
	subject, _, err := h.s.Subject(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteBudget(ctx, subject); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "budget", subject, nil)
	return struct{}{}, nil
}
