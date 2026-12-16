package persistence

import (
	"context"
	"time"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain/spend"
)

type budgetPO struct {
	Subject   string                   `db:"subject,pk"`
	Limits    cask.JSON[[]spend.Limit] `db:"limits"`
	UpdatedAt time.Time                `db:"updated_at"`
}

func (po budgetPO) domain() spend.Budget {
	return spend.Budget{Subject: po.Subject, Limits: po.Limits.V, UpdatedAt: po.UpdatedAt}
}

// Budgets lists the budgets by subject.
func (s *Store) Budgets(ctx context.Context) ([]spend.Budget, error) {
	rows, err := s.db.List[budgetPO](ctx, "SELECT * FROM budgets ORDER BY subject")
	return mapRows(rows, budgetPO.domain), err
}

// Budget returns the budget of a subject.
func (s *Store) Budget(ctx context.Context, subject string) (spend.Budget, error) {
	po, err := s.budgets.Get(ctx, subject)
	return po.domain(), mapErr(err)
}

// PutBudget inserts or replaces b.
func (s *Store) PutBudget(ctx context.Context, b *spend.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	b.UpdatedAt = s.stamp()
	po := budgetPO{Subject: b.Subject, Limits: cask.JSON[[]spend.Limit]{V: b.Limits}, UpdatedAt: b.UpdatedAt}
	return mapErr(s.budgets.Upsert(ctx, &po))
}

// DeleteBudget deletes the budget of a subject.
func (s *Store) DeleteBudget(ctx context.Context, subject string) error {
	return mapErr(s.budgets.Delete(ctx, subject))
}
