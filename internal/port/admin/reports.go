package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/reports"
)

// --- usage and audit ---

// summaryRequest reads the time range, grouping and filters of a usage
// summary.
func (a *API) summaryRequest(r *http.Request) (reports.SummaryRequest, error) {
	from, to, err := a.timeRange(r)
	if err != nil {
		return reports.SummaryRequest{}, err
	}
	q := r.URL.Query()
	return reports.SummaryRequest{From: from, To: to, By: reports.GroupBy(q.Get("by")), Split: reports.GroupBy(q.Get("split")), Member: q.Get("member"),
		Application: q.Get("application"), Project: q.Get("project"), Session: q.Get("session")}, nil
}

func (a *API) usageSummary(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	req, err := a.summaryRequest(r)
	if err != nil {
		return err
	}
	sum, err := a.svc.Reports.Summary(r.Context(), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, sum)
}

func (a *API) recentUsage(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	v := r.URL.Query()
	req := reports.RecentRequest{Member: v.Get("member"), Application: v.Get("application"), Session: v.Get("session"), TraceID: v.Get("trace_id")}
	list, err := a.svc.Reports.Recent(r.Context(), req, q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "requests", list)
}

func (a *API) auditLog(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Reports.Audit(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "entries", list)
}

func (a *API) status(w http.ResponseWriter, _ *http.Request, _ *inference.Principal) error {
	return reply(w, http.StatusOK, a.svc.Reports.Status())
}

// --- self service ---

func (a *API) me(w http.ResponseWriter, _ *http.Request, p *inference.Principal) error {
	if p.Console {
		return reply(w, http.StatusOK, map[string]any{"member": p.Member})
	}
	if p.Ward != nil {
		return reply(w, http.StatusOK, map[string]any{"member": p.Member, "ward": p.Ward})
	}
	return reply(w, http.StatusOK, map[string]any{"member": p.Member, "key": p.Key, "application": map[string]any{"id": p.Application.ID, "name": p.Application.Name}})
}

func (a *API) myUsage(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	req, err := a.summaryRequest(r)
	if err != nil {
		return err
	}
	sum, err := a.svc.Reports.OwnSummary(r.Context(), p.Member.ID, p.Key.ApplicationID, req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, sum)
}
