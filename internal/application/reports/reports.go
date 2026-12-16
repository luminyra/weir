// Package reports answers what weir did: usage summaries and recent
// requests, the audit log, and the state of the configuration served.
package reports

import (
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
}

// SummaryRequest asks for a usage summary. The references are IDs or
// names; empty ones do not filter.
type SummaryRequest struct {
	From, To    time.Time
	By          GroupBy
	Member      string
	Application string
	Project     string
	Session     string
}

// Summary is a usage summary with its totals.
type Summary struct {
	From          time.Time   `json:"from"`
	To            time.Time   `json:"to"`
	Rows          []UsageRow  `json:"rows"`
	TotalCost     toll.Amount `json:"total_cost"`
	TotalRequests int64       `json:"total_requests"`
}

// Summary totals the usage req selects, by member unless it says
// otherwise.
func (s *Service) Summary(ctx context.Context, req SummaryRequest) (Summary, error) {
	q := UsageQuery{From: req.From, To: req.To, By: req.By, Session: req.Session}
	if q.By == "" {
		q.By = ByMember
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
	return s.summarize(ctx, q, req.Project)
}

// OwnSummary totals a member's usage of one application, or of all with a
// zero application, by day unless req says otherwise; req's member and
// application are ignored.
func (s *Service) OwnSummary(ctx context.Context, member, application uuid.UUID, req SummaryRequest) (Summary, error) {
	q := UsageQuery{From: req.From, To: req.To, By: req.By, Session: req.Session, Member: &member}
	if application != (uuid.UUID{}) {
		q.Application = &application
	}
	if q.By == "" {
		q.By = ByDay
	}
	return s.summarize(ctx, q, req.Project)
}

func (s *Service) summarize(ctx context.Context, q UsageQuery, project string) (Summary, error) {
	if project != "" {
		p, err := s.Directory.Project(ctx, project)
		if err != nil {
			return Summary{}, err
		}
		q.Project = &p.ID
	}
	rows, err := s.Repo.SummarizeUsage(ctx, q)
	if errors.Is(err, ErrBadGroup) {
		return Summary{}, domain.Violation("by must be member, application, project, key, route, provider, credential, model, day or session")
	}
	if err != nil {
		return Summary{}, err
	}
	s.name(rows, q.By)
	out := Summary{From: q.From, To: q.To, Rows: rows}
	for _, row := range rows {
		out.TotalCost += row.Cost
		out.TotalRequests += row.Requests
	}
	return out, nil
}

// name names the member and project groups the gateway knows.
func (s *Service) name(rows []UsageRow, by GroupBy) {
	kind := map[GroupBy]string{ByMember: spend.SubjectMember, ByProject: spend.SubjectProject}[by]
	if kind == "" || s.Runtime == nil {
		return
	}
	for i := range rows {
		if _, err := uuid.Parse(rows[i].Group); err == nil {
			rows[i].Name = s.Runtime.SubjectName(spend.Subject(kind, rows[i].Group))
		}
	}
}

// RecentRequest selects recent requests. The references are IDs or
// names; empty fields do not filter.
type RecentRequest struct {
	Member      string
	Application string
	Session     string
	TraceID     string
}

// Recent lists the requests req selects, newest first.
func (s *Service) Recent(ctx context.Context, req RecentRequest, q page.Query) (page.Page[usage.Record], error) {
	f := UsageFilter{Session: req.Session, TraceID: req.TraceID}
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
	return s.Repo.UsagePage(ctx, f, q)
}

// Audit lists audit entries, newest first.
func (s *Service) Audit(ctx context.Context, q page.Query) (page.Page[audit.Entry], error) {
	return s.Repo.AuditPage(ctx, q)
}

// Status is the state of the configuration served.
type Status struct {
	Routes   int      `json:"routes"`
	Problems []string `json:"problems"`
	Budgets  bool     `json:"budgets"`
}

// Status returns the state of the configuration served.
func (s *Service) Status() Status {
	routes, problems := s.Runtime.Served()
	return Status{Routes: routes, Problems: problems, Budgets: s.Budgets}
}
