package admin

import (
	"net/http"

	"github.com/luminyra/errs"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/application/reports"
)

// --- usage and audit ---

// summaryRequest reads the time range, grouping, filters and page of a
// usage summary.
func (a *API) summaryRequest(r *http.Request) (reports.SummaryRequest, error) {
	from, to, err := a.timeRange(r)
	if err != nil {
		return reports.SummaryRequest{}, err
	}
	pg, err := pageQuery(r)
	if err != nil {
		return reports.SummaryRequest{}, err
	}
	q := r.URL.Query()
	return reports.SummaryRequest{From: from, To: to, By: reports.GroupBy(q.Get("by")), Split: reports.GroupBy(q.Get("split")), Member: q.Get("member"),
		Application: q.Get("application"), Project: q.Get("project"), Session: q.Get("session"), EndUser: q.Get("end_user"), Page: pg}, nil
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
	req := reports.RecentRequest{Member: v.Get("member"), Application: v.Get("application"), Session: v.Get("session"), EndUser: v.Get("end_user"), TraceID: v.Get("trace_id")}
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
	v := r.URL.Query()
	req := reports.AuditRequest{Actor: v.Get("actor"), Action: v.Get("action"), Resource: v.Get("resource")}
	if req.From, err = timeParam(r, "from", req.From); err != nil {
		return err
	}
	if req.To, err = timeParam(r, "to", req.To); err != nil {
		return err
	}
	list, err := a.svc.Reports.Audit(r.Context(), req, q)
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

// endUserUsage totals what the end users of the caller's application used.
// Only the application's own keys may ask: a member's key would show the
// member what others' requests used.
func (a *API) endUserUsage(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if !p.Key.EndUsers {
		return errs.New("not an application's own key", trans.Status(trans.PermissionDenied),
			errs.Public.Attr("only an application's own key, one with end_users, may read what its end users used"))
	}
	req, err := a.summaryRequest(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	if v, ok := q["resource"]; ok {
		if len(v) != 1 || v[0] == "" || len(q["end_user"]) != 1 {
			return badRequest("name one end user and one resource")
		}
		req.Resource = v[0]
	}
	sum, err := a.svc.Reports.EndUserSummary(r.Context(), p.Key.ApplicationID, req)
	if err != nil {
		return fail(err)
	}
	if sum.Resource != "" && a.svc.Budgets.Enabled() {
		for _, l := range p.ResourceLimits() {
			if l.Window == budget.Day && (sum.DailyLimit == 0 || l.Max < sum.DailyLimit) {
				sum.DailyLimit = l.Max
			}
		}
	}
	return reply(w, http.StatusOK, sum)
}
