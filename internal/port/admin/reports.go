package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/members"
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

// me says who the request comes from, and whether they have a console
// password of their own.
func (a *API) me(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	// A key's principal is cached and carries no picture: read the member
	// afresh, so that their own edits show at once.
	member := p.Member
	if !p.Console {
		if m, err := a.svc.Members.Member(r.Context(), member.ID.String()); err == nil {
			member = m
		}
	}
	body := map[string]any{"member": member}
	if a.console.ConsoleStore != nil {
		body["password"] = p.Console || a.console.hasPassword(r.Context(), member)
	}
	switch {
	case p.Console:
	case p.Ward != nil:
		body["ward"] = p.Ward
	default:
		body["key"], body["application"] = p.Key, map[string]any{"id": p.Application.ID, "name": p.Application.Name}
	}
	return reply(w, http.StatusOK, body)
}

// updateMe changes the signed-in member's own name, email or picture.
func (a *API) updateMe(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	// The edit runs again if the transaction is retried, so the body is
	// read once and kept.
	body := &bodyPatch{r: r}
	m, err := a.svc.Members.UpdateProfile(r.Context(), actorOf(p), func(pr *members.Profile) error { return body.Apply(pr) })
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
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
