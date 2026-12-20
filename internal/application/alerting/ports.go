package alerting

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/toll/budget"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
)

// Notifier queues alerts and tests alert endpoints. *alerts.Notifier
// implements it.
type Notifier interface {
	Emit(ctx context.Context, e alert.Event) error
	SendTest(ctx context.Context, ep alert.Endpoint) error
}

// Repository keeps alert endpoints and finds the keys about to expire.
// *persistence.Store implements it.
type Repository interface {
	AlertEndpoint(ctx context.Context, id uuid.UUID) (alert.Endpoint, error)
	AlertEndpointByName(ctx context.Context, name string) (alert.Endpoint, error)
	AlertEndpointsPage(ctx context.Context, q page.Query) (page.Page[alert.Endpoint], error)
	CreateAlertEndpoint(ctx context.Context, e *alert.Endpoint) error
	UpdateAlertEndpoint(ctx context.Context, e *alert.Endpoint) error
	DeleteAlertEndpoint(ctx context.Context, id uuid.UUID) error

	// KeysExpiring lists the usable keys that expire between now and
	// before.
	KeysExpiring(ctx context.Context, now, before time.Time) ([]access.Key, error)
}

// Tracker reads what a subject spent in a window. *budget.Tracker
// implements it.
type Tracker interface {
	Spent(ctx context.Context, subject string, w budget.Window) (budget.Spend, error)
}

// Names names members and budget subjects as the serving gateway knows
// them. *inference.Router implements it.
type Names interface {
	// MemberName returns a member's name, or its ID when unknown.
	MemberName(id uuid.UUID) string
	// SubjectName names the member or project of a budget subject, empty
	// for another or an unknown one.
	SubjectName(subject string) string
}

// Changes commits changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
}

// Patch is a partial change from a request.
type Patch interface {
	// Fields reports the top-level fields the change sets.
	Fields() (map[string]bool, error)
	// Apply sets those fields on v.
	Apply(v any) error
}
