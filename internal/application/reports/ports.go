package reports

import (
	"context"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/usage"
)

// Repository reads usage and the audit log. *persistence.Store
// implements it.
type Repository interface {
	// SummarizeUsage totals requests by a dimension, most expensive
	// first, or by end user a page in their order; an unknown dimension
	// is [ErrBadGroup].
	SummarizeUsage(ctx context.Context, q UsageQuery) ([]UsageRow, error)
	UsagePage(ctx context.Context, f UsageFilter, q page.Query) (page.Page[usage.Record], error)
	AuditPage(ctx context.Context, f AuditFilter, q page.Query) (page.Page[audit.Entry], error)
	// Application returns an application by ID or name.
	Application(ctx context.Context, ref string) (app.Application, error)
	// LinkedApplication returns the application linked to a ward app, or
	// domain.ErrNotFound for none and domain.ErrConflict for ambiguous links.
	LinkedApplication(ctx context.Context, issuer, appID string) (app.Application, error)
	// TraceUsage totals the requests of a trace of an application, those
	// under way included, and lists the first limit of them.
	TraceUsage(ctx context.Context, application uuid.UUID, traceID string, limit int) (TraceUsage, error)
}

// TraceUsage is what the requests of one trace used.
type TraceUsage struct {
	Requests int
	Cost     toll.Amount
	// Withheld is the part of Cost of the requests whose usage could not be
	// stored in time, inference.Unstored.
	Withheld     toll.Amount
	CostMayBeLow bool
	// Status is the least certain status of the requests.
	Status usage.CostStatus
	// First are the first requests, oldest first.
	First []usage.Record
}

// Directory resolves members and projects by ID or name.
// *members.Service implements it.
type Directory interface {
	Member(ctx context.Context, ref string) (access.Member, error)
	Project(ctx context.Context, ref string) (access.Project, error)
}

// Runtime is what the serving gateway knows. *inference.Router implements
// it.
type Runtime interface {
	// SubjectName names the member or project of a budget subject, empty
	// for an unknown one.
	SubjectName(subject string) string
	// Served counts the routes the gateway serves and lists the problems
	// of its configuration.
	Served() (routes int, problems []string)
}
