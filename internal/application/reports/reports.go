// Package reports answers what weir did: usage summaries and recent
// requests, the audit log, and the state of the configuration served.
package reports

import (
	"cmp"
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/usage"
)

// Service runs the report queries.
type Service struct {
	Repo       Repository
	Operations OperationsReader
	Directory  Directory
	// Runtime is the serving gateway; it may be set after the gateway is
	// built, before the first request.
	Runtime Runtime
	// Budgets is true when budgets are enforced.
	Budgets bool
	// MCP is true when the MCP gateway is on.
	MCP bool
}

// SummaryRequest asks for a usage summary. The references are IDs or
// names; empty ones do not filter.
type SummaryRequest struct {
	From, To    time.Time
	By          GroupBy
	Split       GroupBy
	Member      string
	Application string
	Project     string
	Session     string
	// EndUser is the ID of an end user of Application, in its own terms.
	EndUser string
	// Resource selects one end user's resource within the application.
	Resource string
	// Page is the page of a summary by end user, which is the one that
	// comes in pages.
	Page page.Query
}

// Summary is a usage summary with its totals, which are of the rows it
// has. Next, when not empty, fetches the next page of one by end user.
type Summary struct {
	From          time.Time   `json:"from"`
	To            time.Time   `json:"to"`
	Rows          []UsageRow  `json:"rows"`
	TotalCost     toll.Amount `json:"total_cost"`
	TotalRequests int64       `json:"total_requests"`
	Next          string      `json:"next,omitempty"`
	// Resource confirms that the resource filter was applied, even without rows.
	Resource string `json:"resource,omitempty"`
	// DailyLimit is the per-resource cap, absent when none is enforced.
	DailyLimit toll.Amount `json:"daily_limit,omitzero"`
}

// Summary totals the usage req selects, by member unless it says
// otherwise.
func (s *Service) Summary(ctx context.Context, req SummaryRequest) (Summary, error) {
	q := UsageQuery{From: req.From, To: req.To, By: req.By, Split: req.Split, Session: req.Session, EndUser: req.EndUser}
	if q.By == "" {
		q.By = ByMember
	}
	if (q.By == ByEndUser || q.EndUser != "") && req.Application == "" {
		return Summary{}, domain.Invalid("application", "name the application whose end users you ask for: their IDs are its own")
	}
	if req.Member != "" {
		m, err := s.Directory.Member(ctx, req.Member)
		if err != nil {
			return Summary{}, err
		}
		q.Member = &m.ID
	}
	if req.Application != "" {
		a, err := s.Repo.Application(ctx, req.Application)
		if err != nil {
			return Summary{}, err
		}
		q.Application = &a.ID
	}
	return s.summarize(ctx, q, req.Project, req.Page)
}

// EndUserSummary totals what the end users of an application used, over
// all of its keys, by end user unless req says otherwise: by day or model
// as well, of one end user or all. Requests that name none are left out;
// req's member, application, project and session are ignored.
func (s *Service) EndUserSummary(ctx context.Context, application uuid.UUID, req SummaryRequest) (Summary, error) {
	q := UsageQuery{From: req.From, To: req.To, By: req.By, Split: req.Split, Application: &application, EndUsers: true, EndUser: req.EndUser, Resource: req.Resource}
	if q.Resource != "" {
		if err := domain.ValidateEndUser("resource", q.Resource); err != nil {
			return Summary{}, err
		}
		if q.EndUser == "" {
			return Summary{}, domain.Invalid("end_user", "is required with resource")
		}
	}
	if q.By == "" {
		q.By = ByEndUser
	}
	// The other dimensions are the operator's: keys, members, providers.
	if (q.By != ByEndUser && q.By != ByDay && q.By != ByModel) || (q.Split != "" && q.Split != ByDay && q.Split != ByModel) {
		return Summary{}, domain.Violation("by must be end_user, day or model, and split day or model")
	}
	return s.summarize(ctx, q, "", req.Page)
}

// OwnSummary totals a member's usage of one application, or of all with a
// zero application, by day unless req says otherwise; req's member and
// application are ignored.
func (s *Service) OwnSummary(ctx context.Context, member, application uuid.UUID, req SummaryRequest) (Summary, error) {
	q := UsageQuery{From: req.From, To: req.To, By: req.By, Split: req.Split, Session: req.Session, Member: &member}
	if application != (uuid.UUID{}) {
		q.Application = &application
	}
	if q.By == "" {
		q.By = ByDay
	}
	if q.By == ByEndUser || req.EndUser != "" {
		return Summary{}, domain.Violation("end users are an application's: ask /weir/v1/me/end-users/usage with its own key")
	}
	return s.summarize(ctx, q, req.Project, req.Page)
}

func (s *Service) summarize(ctx context.Context, q UsageQuery, project string, pg page.Query) (Summary, error) {
	limit := 0
	if q.EndUser != "" {
		if err := domain.ValidateEndUser("end_user", q.EndUser); err != nil {
			return Summary{}, err
		}
	}
	if q.Split == ByEndUser {
		return Summary{}, domain.Invalid("split", "cannot be end_user: ask by=end_user and split that")
	}
	if q.By == ByEndUser {
		var err error
		if q.After, err = parseEndUserCursor(pg.After); err != nil {
			return Summary{}, err
		}
		limit = min(cmp.Or(max(pg.Limit, 0), 50), page.Max)
		q.Limit = limit + 1 // one more says whether another page follows
		q.EndUsers = true
	}
	if project != "" {
		p, err := s.Directory.Project(ctx, project)
		if err != nil {
			return Summary{}, err
		}
		q.Project = &p.ID
	}
	rows, err := s.Repo.SummarizeUsage(ctx, q)
	if errors.Is(err, ErrBadGroup) {
		return Summary{}, domain.Violation("by and split must be member, application, project, key, route, provider, credential, model, day, session or, as by alone, end_user")
	}
	if err != nil {
		return Summary{}, err
	}
	next := ""
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next = EndUserRow{EndUser: last.Group, Split: last.Split}.cursor()
	}
	s.name(rows, q.By, func(r *UsageRow) (string, *string) { return r.Group, &r.Name })
	s.name(rows, q.Split, func(r *UsageRow) (string, *string) { return r.Split, &r.SplitName })
	out := Summary{From: q.From, To: q.To, Rows: rows, Next: next, Resource: q.Resource}
	for _, row := range rows {
		out.TotalCost += row.Cost
		out.TotalRequests += row.Requests
	}
	return out, nil
}

// name names the members and projects the gateway knows in one
// dimension of rows, which field picks.
func (s *Service) name(rows []UsageRow, by GroupBy, field func(*UsageRow) (string, *string)) {
	kind := map[GroupBy]string{ByMember: spend.SubjectMember, ByProject: spend.SubjectProject}[by]
	if kind == "" || s.Runtime == nil {
		return
	}
	for i := range rows {
		id, name := field(&rows[i])
		if _, err := uuid.Parse(id); err == nil {
			*name = s.Runtime.SubjectName(spend.Subject(kind, id))
		}
	}
}

// RecentRequest selects recent requests. The references are IDs or
// names; empty fields do not filter.
type RecentRequest struct {
	Member      string
	Application string
	Project     string
	Session     string
	// EndUser is the ID of an end user of Application.
	EndUser string
	TraceID string
	// From and To bound when the request came, From included.
	From, To time.Time
}

// Recent lists the requests req selects, newest first.
func (s *Service) Recent(ctx context.Context, req RecentRequest, q page.Query) (page.Page[usage.Record], error) {
	f := UsageFilter{Session: req.Session, EndUser: req.EndUser, TraceID: req.TraceID, From: req.From, To: req.To}
	if req.EndUser != "" {
		if req.Application == "" {
			return page.Page[usage.Record]{}, domain.Invalid("application", "name the application whose end user you ask for: their IDs are its own")
		}
		if err := domain.ValidateEndUser("end_user", req.EndUser); err != nil {
			return page.Page[usage.Record]{}, err
		}
	}
	if req.Member != "" {
		m, err := s.Directory.Member(ctx, req.Member)
		if err != nil {
			return page.Page[usage.Record]{}, err
		}
		f.Member = &m.ID
	}
	if req.Application != "" {
		a, err := s.Repo.Application(ctx, req.Application)
		if err != nil {
			return page.Page[usage.Record]{}, err
		}
		f.Application = &a.ID
	}
	if req.Project != "" {
		p, err := s.Directory.Project(ctx, req.Project)
		if err != nil {
			return page.Page[usage.Record]{}, err
		}
		f.Project = &p.ID
	}
	return s.Repo.UsagePage(ctx, f, q)
}

// AuditRequest selects audit entries; empty fields do not filter.
type AuditRequest struct {
	// Actor is the member who made the change, by ID or name. An ID also
	// finds the entries of a member who was deleted.
	Actor string
	// Action and Resource are the words the log keeps, such as update and
	// provider.
	Action, Resource string
	// From and To bound when the change was made, From included.
	From, To time.Time
}

// AuditFilter selects audit entries; its zero value selects all.
type AuditFilter struct {
	Actor            *uuid.UUID
	Action, Resource string
	// From is included, To is not; a zero time is no bound.
	From, To time.Time
}

// Audit lists the audit entries req selects, newest first.
func (s *Service) Audit(ctx context.Context, req AuditRequest, q page.Query) (page.Page[audit.Entry], error) {
	f := AuditFilter{Action: req.Action, Resource: req.Resource, From: req.From, To: req.To}
	if req.Actor != "" {
		id, err := uuid.Parse(req.Actor)
		if err != nil {
			m, err := s.Directory.Member(ctx, req.Actor)
			if err != nil {
				return page.Page[audit.Entry]{}, err
			}
			id = m.ID
		}
		f.Actor = &id
	}
	return s.Repo.AuditPage(ctx, f, q)
}

// Status is the state of the configuration served.
type Status struct {
	Routes   int      `json:"routes"`
	Problems []string `json:"problems"`
	Budgets  bool     `json:"budgets"`
	MCP      bool     `json:"mcp"`
}

// Status returns the state of the configuration served.
func (s *Service) Status() Status {
	routes, problems := s.Runtime.Served()
	return Status{Routes: routes, Problems: problems, Budgets: s.Budgets, MCP: s.MCP}
}
