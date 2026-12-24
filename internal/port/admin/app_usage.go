package admin

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
)

var traceID = regexp.MustCompile("^[0-9a-f]{32}$")

// readableApp is the application whose usage a principal asks for: an
// admin names it, and another reads that of its ward app alone.
func (a *API) readableApp(r *http.Request, p *inference.Principal) (uuid.UUID, error) {
	ref := r.URL.Query().Get("application")
	if p.IsAdmin() {
		if ref == "" {
			return uuid.UUID{}, badRequest("name the application in the application parameter")
		}
		app, err := a.svc.Reports.Application(r.Context(), ref)
		return app.ID, fail(err)
	}
	if ref != "" {
		return uuid.UUID{}, badRequest("the application is that of the token; leave the application parameter out")
	}
	app, err := a.svc.Reports.LinkedApplication(r.Context(), p.Ward.Issuer, p.Ward.AppID)
	if errors.Is(err, domain.ErrNotFound) {
		return uuid.UUID{}, errs.Wrap(err, "linked application", trans.Status(trans.PermissionDenied),
			errs.Public.Attr("no weir application is linked to the ward app of this token"))
	}
	return app.ID, fail(err)
}

// appUsage serves the usage summary of one application.
func (a *API) appUsage(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	for name := range r.URL.Query() {
		if !slices.Contains([]string{"from", "to", "by", "split", "session", "application"}, name) {
			return badRequest("unknown parameter " + name)
		}
	}
	id, err := a.readableApp(r, p)
	if err != nil {
		return err
	}
	req, err := a.summaryRequest(r)
	if err != nil {
		return err
	}
	sum, err := a.svc.Reports.AppSummary(r.Context(), id, req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, sum)
}

// appCosts serves what the requests of a trace cost their application.
func (a *API) appCosts(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	trace := r.PathValue("trace_id")
	if !traceID.MatchString(trace) {
		return badRequest("the trace ID must be 32 lowercase hex digits")
	}
	id, err := a.readableApp(r, p)
	if err != nil {
		return err
	}
	costs, err := a.svc.Reports.Costs(r.Context(), id, trace)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, costs)
}
