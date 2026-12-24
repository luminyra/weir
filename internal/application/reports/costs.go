package reports

import (
	"context"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/usage"
)

// Costs is what the requests of one trace cost their application.
type Costs struct {
	TraceID string `json:"trace_id"`
	// Status is the least certain status of the requests, and Settled
	// whether Cost can be charged for.
	Status   usage.CostStatus `json:"status"`
	Settled  bool             `json:"settled"`
	Cost     toll.Amount      `json:"cost"`
	Requests []RequestCost    `json:"requests"`
}

// RequestCost is what an application may know of one of its requests:
// nothing of the provider that served it.
type RequestCost struct {
	ID              uuid.UUID        `json:"id"`
	CreatedAt       time.Time        `json:"created_at"`
	RequestID       string           `json:"request_id"`
	Route           string           `json:"route"`
	Status          int              `json:"status"`
	ErrorKind       string           `json:"error_kind"`
	CostStatus      usage.CostStatus `json:"cost_status"`
	Cost            toll.Amount      `json:"cost"`
	InputTokens     int64            `json:"input_tokens"`
	CacheReadTokens int64            `json:"cache_read_tokens"`
	CacheWrite      int64            `json:"cache_write_tokens"`
	OutputTokens    int64            `json:"output_tokens"`
	DurationMillis  int              `json:"duration_ms"`
	ProjectID       *uuid.UUID       `json:"project_id,omitempty"`
	MemberID        *uuid.UUID       `json:"member_id,omitempty"`
	KeyID           string           `json:"key_id,omitempty"`
	Session         string           `json:"session,omitempty"`
}

// Application returns an application by ID or name.
func (s *Service) Application(ctx context.Context, ref string) (app.Application, error) {
	return s.Repo.Application(ctx, ref)
}

// LinkedApplication returns the application linked to a ward app.
func (s *Service) LinkedApplication(ctx context.Context, issuer, appID string) (app.Application, error) {
	return s.Repo.LinkedApplication(ctx, issuer, appID)
}

// Costs returns what the requests of a trace cost an application, those
// under way included. A trace without any is domain.ErrNotFound.
func (s *Service) Costs(ctx context.Context, application uuid.UUID, traceID string) (Costs, error) {
	// A request that ends meanwhile is in both, never in neither.
	records, err := s.Repo.PendingUsage(ctx, application, traceID)
	if err != nil {
		return Costs{}, err
	}
	pending := len(records)
	for q := (page.Query{Limit: page.Max}); ; {
		p, err := s.Repo.UsagePage(ctx, UsageFilter{Application: &application, TraceID: traceID}, q)
		if err != nil {
			return Costs{}, err
		}
		records = append(records, p.Items...)
		if q.After = p.Next; q.After == "" {
			break
		}
	}
	if len(records) == 0 {
		return Costs{}, domain.ErrNotFound
	}
	logged := map[uuid.UUID]bool{}
	for _, r := range records[pending:] {
		logged[r.ID] = true
	}
	out := Costs{TraceID: traceID, Requests: make([]RequestCost, 0, len(records))}
	for i, r := range records {
		if i < pending && logged[r.ID] {
			continue
		}
		out.Status = out.Status.Worse(r.CostStatus)
		out.Cost += r.Cost
		out.Requests = append(out.Requests, RequestCost{ID: r.ID, CreatedAt: r.CreatedAt, RequestID: r.RequestID, Route: r.Route,
			Status: r.Status, ErrorKind: r.ErrorKind, CostStatus: r.CostStatus, Cost: r.Cost,
			InputTokens: r.InputTokens, CacheReadTokens: r.CacheReadTokens, CacheWrite: r.CacheWrite5m + r.CacheWrite1h, OutputTokens: r.OutputTokens,
			DurationMillis: r.DurationMillis, ProjectID: r.ProjectID, MemberID: r.MemberID, KeyID: r.KeyID, Session: r.Session})
	}
	slices.SortFunc(out.Requests, func(a, b RequestCost) int { return a.CreatedAt.Compare(b.CreatedAt) })
	out.Settled = out.Status.Settled()
	return out, nil
}

// AppSummary totals the usage of one application, by day unless req says
// otherwise, by the dimensions that say nothing of its providers.
func (s *Service) AppSummary(ctx context.Context, application uuid.UUID, req SummaryRequest) (Summary, error) {
	q := UsageQuery{From: req.From, To: req.To, By: req.By, Split: req.Split, Session: req.Session, Application: &application}
	if q.By == "" {
		q.By = ByDay
	}
	for _, by := range []GroupBy{q.By, q.Split} {
		if !slices.Contains([]GroupBy{"", ByDay, ByModel, ByRoute, ByKey, ByMember, ByProject, BySession}, by) {
			return Summary{}, domain.Violation("by and split must be day, model, route, key, member, project or session")
		}
	}
	return s.summarize(ctx, q, "", page.Query{})
}
