package persistence

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// findPage reads one page of t's rows matching filter, in order, a
// column with "-" for descending.
func findPage[P, D any](ctx context.Context, t *cask.Table[P], filter any, order string, q page.Query, conv func(P) (D, error)) (page.Page[D], error) {
	if q.Limit < 0 || q.Limit > page.Max {
		return page.Page[D]{}, domain.Invalid("limit", "must be between 1 and 500")
	}
	opts := []cask.FindOption{cask.Order(order, strings.TrimPrefix(order, "-")), cask.After(q.After)}
	if q.Limit > 0 {
		opts = append(opts, cask.Limit(q.Limit))
	}
	p, err := t.Page(ctx, filter, opts...)
	if errors.Is(err, cask.ErrBadCursor) {
		return page.Page[D]{}, domain.Invalid("after", "is not a cursor of this list")
	}
	if err != nil {
		return page.Page[D]{}, err
	}
	out := page.Page[D]{Items: make([]D, 0, len(p.Items)), Next: p.Next}
	for _, row := range p.Items {
		d, err := conv(row)
		if err != nil {
			return page.Page[D]{}, err
		}
		out.Items = append(out.Items, d)
	}
	return out, nil
}

func plain[P, D any](f func(P) D) func(P) (D, error) {
	return func(p P) (D, error) { return f(p), nil }
}

// MembersPage lists members by name.
func (s *Store) MembersPage(ctx context.Context, q page.Query) (page.Page[access.Member], error) {
	return findPage(ctx, s.members, nil, "name", q, plain(memberPO.domain))
}

// ProjectsPage lists projects by name.
func (s *Store) ProjectsPage(ctx context.Context, q page.Query) (page.Page[access.Project], error) {
	return findPage(ctx, s.projects, nil, "name", q, plain(projectPO.domain))
}

// ApplicationKeys lists keys, those of one member or application when member
// or application is not nil, newest first.
func (s *Store) ApplicationKeys(ctx context.Context, member, application *uuid.UUID, q page.Query) (page.Page[access.Key], error) {
	filter := struct {
		MemberID      *uuid.UUID `db:"member_id"`
		ApplicationID *uuid.UUID `db:"application_id"`
	}{member, application}
	return findPage(ctx, s.apiKeys, filter, "-created_at", q, plain(keyPO.domain))
}

// ProvidersPage lists providers by name, with decrypted credentials.
func (s *Store) ProvidersPage(ctx context.Context, q page.Query) (page.Page[upstream.Provider], error) {
	p, err := findPage(ctx, s.providers, nil, "name", q, plain(providerPO.domain))
	if err != nil {
		return p, err
	}
	if p.Items, err = s.withCredentials(ctx, p.Items, false); err != nil {
		return p, err
	}
	return p, s.withProxies(ctx, p.Items)
}

// RoutesPage lists routes by name.
func (s *Store) RoutesPage(ctx context.Context, q page.Query) (page.Page[routing.Route], error) {
	return findPage(ctx, s.routes, nil, "name", q, plain(routePO.domain))
}

// ModelsPage lists model settings by name.
func (s *Store) ModelsPage(ctx context.Context, q page.Query) (page.Page[routing.Model], error) {
	return findPage(ctx, s.models, nil, "name", q, plain(modelPO.domain))
}

// BudgetsPage lists budgets by subject.
func (s *Store) BudgetsPage(ctx context.Context, q page.Query) (page.Page[spend.Budget], error) {
	return findPage(ctx, s.budgets, nil, "subject", q, plain(budgetPO.domain))
}

// AuditPage lists the audit entries f selects, newest first.
func (s *Store) AuditPage(ctx context.Context, f reports.AuditFilter, q page.Query) (page.Page[audit.Entry], error) {
	filter := struct {
		ActorMemberID *uuid.UUID `db:"actor_member_id"`
		Action        *string    `db:"action"`
		Resource      *string    `db:"resource"`
		From          *time.Time `db:"created_at,gte"`
		To            *time.Time `db:"created_at,lt"`
	}{ActorMemberID: f.Actor}
	if f.Action != "" {
		filter.Action = &f.Action
	}
	if f.Resource != "" {
		filter.Resource = &f.Resource
	}
	if !f.From.IsZero() {
		filter.From = new(f.From.UTC())
	}
	if !f.To.IsZero() {
		filter.To = new(f.To.UTC())
	}
	return findPage(ctx, s.audit, filter, "-created_at", q, plain(auditPO.domain))
}

// UsagePage lists the usage records f selects, newest first.
func (s *Store) UsagePage(ctx context.Context, f reports.UsageFilter, q page.Query) (page.Page[Usage], error) {
	filter := struct {
		MemberID      *uuid.UUID `db:"member_id"`
		ApplicationID *uuid.UUID `db:"application_id"`
		ProjectID     *uuid.UUID `db:"project_id"`
		Session       *string    `db:"session"`
		EndUser       *string    `db:"end_user"`
		TraceID       *string    `db:"trace_id"`
		From          *time.Time `db:"created_at,gte"`
		To            *time.Time `db:"created_at,lt"`
	}{MemberID: f.Member, ApplicationID: f.Application, ProjectID: f.Project}
	if f.Session != "" {
		filter.Session = &f.Session
	}
	if f.EndUser != "" {
		filter.EndUser = &f.EndUser
	}
	if f.TraceID != "" {
		filter.TraceID = &f.TraceID
	}
	if !f.From.IsZero() {
		filter.From = new(f.From.UTC())
	}
	if !f.To.IsZero() {
		filter.To = new(f.To.UTC())
	}
	return findPage(ctx, s.usage, filter, "-created_at", q, plain(usagePO.domain))
}
