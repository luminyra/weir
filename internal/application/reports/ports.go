package reports

import (
	"context"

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
	AuditPage(ctx context.Context, q page.Query) (page.Page[audit.Entry], error)
	// Application returns an application by ID or name.
	Application(ctx context.Context, ref string) (app.Application, error)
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
