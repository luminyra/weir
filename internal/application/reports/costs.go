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

// maxTraceRequests bounds the requests listed of a trace.
const maxTraceRequests = 100

// Costs is what the requests of one trace cost their application.
type Costs struct {
	TraceID string `json:"trace_id"`
	// Status is the least certain status of the requests, and Settled
	// whether Cost can be charged for.
	Status  usage.CostStatus `json:"status"`
	Settled bool             `json:"settled"`
	Cost    toll.Amount      `json:"cost"`
	// WithheldCost is the part of Cost of requests whose answers weir did
	// not let end, since it could not store their usage in time.
	WithheldCost toll.Amount `json:"withheld_cost"`
	// CostMayBeLow says that an estimate in Cost has a part nobody saw,
	// such as reasoning: left out, or guessed, too low or too high.
	CostMayBeLow bool `json:"cost_may_be_low"`
	// RequestCount counts the requests of the trace, which the totals are
	// of; Requests lists the first of them.
	RequestCount int           `json:"request_count"`
	Requests     []RequestCost `json:"requests"`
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
	CostMayBeLow    bool             `json:"cost_may_be_low"`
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
	t, err := s.Repo.TraceUsage(ctx, application, traceID, maxTraceRequests)
	if err != nil {
		return Costs{}, err
	}
	if t.Requests == 0 {
		return Costs{}, domain.ErrNotFound
	}
	out := Costs{TraceID: traceID, Status: t.Status, Settled: t.Status.Settled(), Cost: t.Cost, WithheldCost: t.Withheld, CostMayBeLow: t.CostMayBeLow,
		RequestCount: t.Requests, Requests: make([]RequestCost, len(t.First))}
	for i, r := range t.First {
		out.Requests[i] = RequestCost{ID: r.ID, CreatedAt: r.CreatedAt, RequestID: r.RequestID, Route: r.Route,
			Status: r.Status, ErrorKind: r.ErrorKind, CostStatus: r.CostStatus, Cost: r.Cost, CostMayBeLow: r.CostMayBeLow,
			InputTokens: r.InputTokens, CacheReadTokens: r.CacheReadTokens, CacheWrite: r.CacheWrite5m + r.CacheWrite1h, OutputTokens: r.OutputTokens,
			DurationMillis: r.DurationMillis, ProjectID: r.ProjectID, MemberID: r.MemberID, KeyID: r.KeyID, Session: r.Session}
	}
	return out, nil
}

// AppSummary totals the usage of one application, by day unless req says
// otherwise, by the dimensions that say nothing of its providers: a model
// is the one the application asked for, not the upstream's.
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
	for _, by := range []*GroupBy{&q.By, &q.Split} {
		if *by == ByModel {
			*by = ByRoute
		}
	}
	if q.By == q.Split {
		return Summary{}, domain.Violation("by and split must differ; model and route are the same here")
	}
	return s.summarize(ctx, q, "", page.Query{})
}
