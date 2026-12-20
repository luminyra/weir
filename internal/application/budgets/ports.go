package budgets

import (
	"context"

	"github.com/luminyra/toll/budget"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/spend"
)

// Repository keeps budgets and reads the keys and applications they are
// for. *persistence.Store implements it.
type Repository interface {
	Budget(ctx context.Context, subject string) (spend.Budget, error)
	BudgetsPage(ctx context.Context, q page.Query) (page.Page[spend.Budget], error)
	PutBudget(ctx context.Context, b *spend.Budget) error
	DeleteBudget(ctx context.Context, subject string) error

	Key(ctx context.Context, id string) (access.Key, error)
	// Application returns an application by ID or name.
	Application(ctx context.Context, ref string) (app.Application, error)
}

// Directory resolves members and projects by ID or name.
// *members.Service implements it.
type Directory interface {
	Member(ctx context.Context, ref string) (access.Member, error)
	Project(ctx context.Context, ref string) (access.Project, error)
}

// Tracker reads what a subject spent in a window. *budget.Tracker
// implements it.
type Tracker interface {
	Spent(ctx context.Context, subject string, w budget.Window) (budget.Spend, error)
}

// Changes commits changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
}
