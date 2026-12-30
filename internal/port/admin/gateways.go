package admin

import (
	"cmp"
	"errors"
	"net/http"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
)

func (a *API) gatewayStatus(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	status, err := a.svc.Gateways.Gateways(r.Context())
	if err != nil {
		return fail(err)
	}
	status.Mode = cmp.Or(a.mode, "serve")
	return reply(w, http.StatusOK, status)
}

func (a *API) publishGateway(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var body struct {
		Revision *int64 `json:"revision"`
		Draft    string `json:"draft"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Revision == nil || body.Draft == "" {
		return badRequest("revision and draft required")
	}
	return a.releaseGateway(w, r, gateways.ReleaseInput{By: actorOf(p), Revision: *body.Revision, Draft: body.Draft})
}

func (a *API) rollbackGateway(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var body struct {
		Revision *int64 `json:"revision"`
		Source   int64  `json:"source"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Revision == nil || body.Source < 1 {
		return badRequest("revision and source required")
	}
	return a.releaseGateway(w, r, gateways.ReleaseInput{By: actorOf(p), Revision: *body.Revision, Source: body.Source})
}

func (a *API) releaseGateway(w http.ResponseWriter, r *http.Request, in gateways.ReleaseInput) error {
	if _, err := a.svc.Gateways.Release.Handle(r.Context(), in); err != nil {
		if old, ok := errors.AsType[*gateways.UnreadableError](err); ok {
			return errs.Wrap(err, "conflict", trans.Status(trans.AlreadyExists), errs.Public.Attr(old.Error()))
		}
		if errors.Is(err, domain.ErrConflict) {
			return errs.Wrap(err, "conflict", trans.Status(trans.AlreadyExists), errs.Public.Attr("gateway revision, draft or provider changed; refresh and review"))
		}
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) drainGateway(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var body struct {
		ID       string `json:"id"`
		Draining *bool  `json:"draining"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Draining == nil {
		return badRequest("draining required")
	}
	if _, err := a.svc.Gateways.Drain.Handle(r.Context(), gateways.DrainInput{By: actorOf(p), ID: body.ID, Draining: *body.Draining}); err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}
