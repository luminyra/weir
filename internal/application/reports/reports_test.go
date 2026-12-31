package reports

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/usage"
)

// world fakes every port of the service in memory.
type world struct {
	member  access.Member
	project access.Project
	app     app.Application
	rows    []UsageRow
	query   UsageQuery
	filter  UsageFilter
	audit   AuditFilter
	fail    error
	trace   TraceUsage
	limit   int
}

func (w *world) LinkedApplication(_ context.Context, issuer, appID string) (app.Application, error) {
	if issuer == w.app.WardIssuer && appID == w.app.WardAppID {
		return w.app, nil
	}
	return app.Application{}, domain.ErrNotFound
}

func (w *world) TraceUsage(_ context.Context, _ uuid.UUID, _ string, limit int) (TraceUsage, error) {
	w.limit = limit
	return w.trace, w.fail
}

func (w *world) SummarizeUsage(_ context.Context, q UsageQuery) ([]UsageRow, error) {
	w.query = q
	if q.By == "nope" {
		return nil, fmt.Errorf("%w %q", ErrBadGroup, q.By)
	}
	if q.Limit > 0 && len(w.rows) > q.Limit {
		return w.rows[:q.Limit], w.fail
	}
	return w.rows, w.fail
}

func (w *world) UsagePage(_ context.Context, f UsageFilter, _ page.Query) (page.Page[usage.Record], error) {
	w.filter = f
	return page.Page[usage.Record]{Items: []usage.Record{{Session: f.Session}}}, w.fail
}

func (w *world) AuditPage(_ context.Context, f AuditFilter, _ page.Query) (page.Page[audit.Entry], error) {
	w.audit = f
	return page.Page[audit.Entry]{Items: []audit.Entry{{Action: "create"}}}, w.fail
}

func (w *world) Application(_ context.Context, ref string) (app.Application, error) {
	if ref == w.app.Name {
		return w.app, nil
	}
	return app.Application{}, domain.ErrNotFound
}

func (w *world) Member(_ context.Context, ref string) (access.Member, error) {
	if ref == w.member.Name {
		return w.member, nil
	}
	return access.Member{}, domain.ErrNotFound
}

func (w *world) Project(_ context.Context, ref string) (access.Project, error) {
	if ref == w.project.Name {
		return w.project, nil
	}
	return access.Project{}, domain.ErrNotFound
}

func (w *world) SubjectName(subject string) string {
	switch subject {
	case "member:" + w.member.ID.String():
		return w.member.Name
	case "project:" + w.project.ID.String():
		return w.project.Name
	}
	return ""
}

func (w *world) Served() (int, []string) { return 2, []string{"problem"} }

func newService() (*Service, *world) {
	w := &world{member: access.Member{ID: uuid.NewV7(), Name: "alice"}, project: access.Project{ID: uuid.NewV7(), Name: "search"},
		app: app.Application{ID: uuid.NewV7(), Name: "tool"}}
	return &Service{Repo: w, Directory: w, Runtime: w, Budgets: true}, w
}

func TestSummary(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	from, to := time.Now().Add(-time.Hour), time.Now()
	w.rows = []UsageRow{{Group: w.member.ID.String(), Requests: 2, Cost: 5}, {Group: "", Requests: 1, Cost: 1}}
	sum, err := s.Summary(ctx, SummaryRequest{From: from, To: to, Member: "alice", Application: "tool", Project: "search", Session: "s"})
	if err != nil || sum.TotalCost != 6 || sum.TotalRequests != 3 || sum.Rows[0].Name != "alice" || sum.Rows[1].Name != "" || !sum.From.Equal(from) {
		t.Fatalf("summary %+v %v", sum, err)
	}
	if q := w.query; q.By != ByMember || *q.Member != w.member.ID || *q.Application != w.app.ID || *q.Project != w.project.ID || q.Session != "s" {
		t.Errorf("query %+v", q)
	}
	w.rows = []UsageRow{{Group: w.project.ID.String()}}
	if sum, err := s.Summary(ctx, SummaryRequest{By: ByProject}); err != nil || sum.Rows[0].Name != "search" {
		t.Errorf("by project %+v %v", sum, err)
	}
	for _, req := range []SummaryRequest{{Member: "bob"}, {Application: "x"}, {Project: "x"}} {
		if _, err := s.Summary(ctx, req); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	if _, err := s.Summary(ctx, SummaryRequest{By: "nope"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad group %v", err)
	}
	w.fail = errors.New("down")
	if _, err := s.Summary(ctx, SummaryRequest{}); err != w.fail {
		t.Errorf("failing store %v", err)
	}
}

func TestOwnSummary(t *testing.T) {
	s, w := newService()
	member, application := uuid.NewV7(), uuid.NewV7()
	if _, err := s.OwnSummary(t.Context(), member, application, SummaryRequest{Member: "bob", Application: "x"}); err != nil {
		t.Fatal(err)
	}
	if q := w.query; q.By != ByDay || *q.Member != member || *q.Application != application {
		t.Errorf("query %+v", q)
	}
	s.Runtime = nil
	w.rows = []UsageRow{{Group: member.String()}}
	if sum, err := s.OwnSummary(t.Context(), member, application, SummaryRequest{By: ByMember}); err != nil || sum.Rows[0].Name != "" {
		t.Errorf("without runtime %+v %v", sum, err)
	}
}

func TestCosts(t *testing.T) {
	s, w := newService()
	w.trace = TraceUsage{Requests: 250, Cost: 7, Withheld: 2, CostMayBeLow: true, Status: usage.CostEstimated,
		First: []usage.Record{{ID: uuid.NewV7(), Cost: 5, CostMayBeLow: true, Provider: "secret", CacheWrite5m: 1, CacheWrite1h: 2}, {}}}
	c, err := s.Costs(t.Context(), w.app.ID, "t")
	if err != nil || !c.Settled || c.Status != usage.CostEstimated || c.Cost != 7 || c.WithheldCost != 2 || !c.CostMayBeLow || c.RequestCount != 250 || w.limit != 100 ||
		len(c.Requests) != 2 || c.Requests[0].Cost != 5 || !c.Requests[0].CostMayBeLow || c.Requests[0].CacheWrite != 3 {
		t.Errorf("costs %+v %v", c, err)
	}
	w.trace.Status = usage.CostPending
	if c, err := s.Costs(t.Context(), w.app.ID, "t"); err != nil || c.Settled {
		t.Errorf("under way %+v %v", c, err)
	}
	w.trace = TraceUsage{}
	if _, err := s.Costs(t.Context(), w.app.ID, "t"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("no record %v", err)
	}
	w.fail = errors.New("down")
	if _, err := s.Costs(t.Context(), w.app.ID, "t"); err != w.fail {
		t.Errorf("failing store %v", err)
	}
}

// An application learns which models it asked for, not the upstreams' names.
func TestAppSummary(t *testing.T) {
	s, w := newService()
	if _, err := s.AppSummary(t.Context(), w.app.ID, SummaryRequest{Split: ByModel}); err != nil || w.query.By != ByDay || w.query.Split != ByRoute || *w.query.Application != w.app.ID {
		t.Errorf("query %+v %v", w.query, err)
	}
	for _, req := range []SummaryRequest{{By: ByProvider}, {By: ByCredential}, {By: ByApplication}, {Split: ByProvider}, {By: "nope"}, {By: ByModel, Split: ByRoute}} {
		if _, err := s.AppSummary(t.Context(), w.app.ID, req); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v", req, err)
		}
	}
}

func TestRecentAuditStatus(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	list, err := s.Recent(ctx, RecentRequest{Member: "alice", Application: "tool", Session: "s", TraceID: "t"}, page.Query{})
	if err != nil || len(list.Items) != 1 || *w.filter.Member != w.member.ID || *w.filter.Application != w.app.ID || w.filter.TraceID != "t" {
		t.Errorf("recent %+v %+v %v", list, w.filter, err)
	}
	if _, err := s.Recent(ctx, RecentRequest{Member: "bob"}, page.Query{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown member %v", err)
	}
	if _, err := s.Recent(ctx, RecentRequest{Application: "x"}, page.Query{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown application %v", err)
	}
	if _, err := s.Recent(ctx, RecentRequest{Project: "x"}, page.Query{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown project %v", err)
	}
	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if _, err := s.Recent(ctx, RecentRequest{Project: "search", From: from, To: to}, page.Query{}); err != nil || *w.filter.Project != w.project.ID || w.filter.From != from || w.filter.To != to {
		t.Errorf("recent of a project and a day %+v %v", w.filter, err)
	}
	if log, err := s.Audit(ctx, AuditRequest{}, page.Query{}); err != nil || len(log.Items) != 1 || w.audit != (AuditFilter{}) {
		t.Errorf("audit %+v %+v %v", log, w.audit, err)
	}
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, err := s.Audit(ctx, AuditRequest{Actor: "alice", Action: "update", Resource: "key", From: day}, page.Query{}); err != nil ||
		*w.audit.Actor != w.member.ID || w.audit.Action != "update" || w.audit.Resource != "key" || w.audit.From != day || !w.audit.To.IsZero() {
		t.Errorf("filtered audit %+v %v", w.audit, err)
	}
	// The ID of a member who is gone still names their entries.
	gone := uuid.NewV7()
	if _, err := s.Audit(ctx, AuditRequest{Actor: gone.String()}, page.Query{}); err != nil || *w.audit.Actor != gone {
		t.Errorf("audit of a deleted member %+v %v", w.audit, err)
	}
	if _, err := s.Audit(ctx, AuditRequest{Actor: "bob"}, page.Query{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("audit of an unknown member %v", err)
	}
	if st := s.Status(); st.Routes != 2 || len(st.Problems) != 1 || !st.Budgets {
		t.Errorf("status %+v", st)
	}
}

func TestEndUserSummary(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	w.rows = []UsageRow{{Group: "a", Split: "m 1", Requests: 1, Cost: 1}, {Group: "b", Requests: 2, Cost: 2}, {Group: "c", Requests: 4, Cost: 4}}
	sum, err := s.EndUserSummary(ctx, w.app.ID, SummaryRequest{Split: ByModel, Member: "bob", Application: "x", Project: "x", Session: "s", Page: page.Query{Limit: 1}})
	if err != nil || len(sum.Rows) != 1 || sum.TotalRequests != 1 || sum.TotalCost != 1 || sum.Next == "" {
		t.Fatalf("first page %+v %v", sum, err)
	}
	if q := w.query; *q.Application != w.app.ID || !q.EndUsers || q.By != ByEndUser || q.Limit != 2 || q.Member != nil || q.Project != nil || q.Session != "" {
		t.Errorf("query %+v", q)
	}
	if sum, err = s.EndUserSummary(ctx, w.app.ID, SummaryRequest{Split: ByModel, Page: page.Query{After: sum.Next}}); err != nil || sum.Next != "" || len(sum.Rows) != 3 {
		t.Errorf("last page %+v %v", sum, err)
	}
	if q := w.query; q.After != (EndUserRow{EndUser: "a", Split: "m 1"}) || q.Limit != 51 {
		t.Errorf("next query %+v", q)
	}
	if _, err := s.EndUserSummary(ctx, w.app.ID, SummaryRequest{By: ByDay, Split: ByModel, EndUser: "a", Page: page.Query{Limit: 1}}); err != nil {
		t.Error(err)
	}
	if q := w.query; q.EndUser != "a" || q.Limit != 0 {
		t.Errorf("by day %+v", q)
	}
	for _, req := range []SummaryRequest{
		{By: ByMember}, {By: ByKey}, {By: ByProvider}, {Split: ByCredential}, {Split: ByEndUser}, {EndUser: "a b"},
		{Page: page.Query{After: "?"}}, {Page: page.Query{After: "YQ"}}, {Page: page.Query{After: "YSAA"}}, {Page: page.Query{After: "IGE"}},
	} {
		if _, err := s.EndUserSummary(ctx, w.app.ID, req); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v", req, err)
		}
	}
}

// End users are an application's: other summaries take them only within
// one, and a member's not at all.
func TestEndUsersNeedAnApplication(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	for _, req := range []SummaryRequest{{By: ByEndUser}, {EndUser: "a"}, {Application: "tool", By: ByDay, Split: ByEndUser}, {Application: "tool", EndUser: "a b"}} {
		if _, err := s.Summary(ctx, req); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v", req, err)
		}
		if req.By != ByDay && req.Application == "" {
			if _, err := s.OwnSummary(ctx, w.member.ID, w.app.ID, req); !errors.Is(err, domain.ErrInvalid) {
				t.Errorf("own %+v: %v", req, err)
			}
		}
	}
	if _, err := s.Summary(ctx, SummaryRequest{Application: "tool", By: ByEndUser, EndUser: "a"}); err != nil || w.query.EndUser != "a" || !w.query.EndUsers {
		t.Errorf("query %+v %v", w.query, err)
	}
	for _, req := range []RecentRequest{{EndUser: "a"}, {Application: "tool", EndUser: "a b"}} {
		if _, err := s.Recent(ctx, req, page.Query{}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("recent %+v: %v", req, err)
		}
	}
	if _, err := s.Recent(ctx, RecentRequest{Application: "tool", EndUser: "a"}, page.Query{}); err != nil || w.filter.EndUser != "a" {
		t.Errorf("filter %+v %v", w.filter, err)
	}
}
