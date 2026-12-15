package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/alerting"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/alert"
)

func (a *API) listAlerts(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Alerts.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "endpoints", list)
}

// endpointReply is the body of a saved endpoint, with the secret weir
// generated, which is shown once.
func endpointReply(v alerting.View, secret string) map[string]any {
	body := map[string]any{"endpoint": v}
	if secret != "" {
		body["secret"] = secret
	}
	return body
}

func (a *API) createAlert(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	e := alert.Endpoint{Format: alert.FormatStandard}
	if err := decode(r, &e); err != nil {
		return err
	}
	v, secret, err := a.svc.Alerts.Create(r.Context(), actorOf(p), e)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, endpointReply(v, secret))
}

func (a *API) getAlert(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	v, err := a.svc.Alerts.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) updateAlert(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, secret, err := a.svc.Alerts.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, endpointReply(v, secret))
}

func (a *API) deleteAlert(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Alerts.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testAlert sends a test alert at once and says what came of it.
func (a *API) testAlert(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	res, err := a.svc.Alerts.Test(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, res)
}
