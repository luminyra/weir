package admin

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/luminyra/hail"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/alerts"
	"github.com/luminyra/weir/internal/domain/core"
	"github.com/luminyra/weir/internal/port/gateway"
)

// alertView is an alert endpoint as the API shows it: the URL without its
// path and query, which often carry a bot's credential, and never the
// secret.
type alertView struct {
	core.AlertEndpoint
	HasSecret bool `json:"has_secret"`
}

func viewAlert(e core.AlertEndpoint) alertView {
	v := alertView{AlertEndpoint: e, HasSecret: e.Secret != ""}
	v.Secret = ""
	if u, err := url.Parse(e.URL); err == nil {
		v.URL = u.Scheme + "://" + u.Host + "/…"
	}
	return v
}

func (a *API) emit(ctx context.Context, e alerts.Event) {
	if a.alerts == nil {
		return
	}
	if err := a.alerts.Emit(ctx, e); err != nil {
		a.logger.WarnContext(ctx, "cannot queue an alert", slog.String("type", e.Type), slog.Any("error", err))
	}
}

func (a *API) alert(r *http.Request) (core.AlertEndpoint, error) {
	ref := r.PathValue("id")
	if id, ok := parseID(ref); ok {
		return a.store.AlertEndpoint(r.Context(), id)
	}
	return a.store.AlertEndpointByName(r.Context(), ref)
}

func (a *API) listAlerts(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.AlertEndpointsPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	views := store.Page[alertView]{Items: make([]alertView, len(list.Items)), Next: list.Next}
	for i, e := range list.Items {
		views.Items[i] = viewAlert(e)
	}
	return replyPage(w, "endpoints", views)
}

// checkSecret generates the secret of a standard endpoint that has none,
// and reports it so that it is shown once.
func checkSecret(e *core.AlertEndpoint) (generated bool, err error) {
	if e.Format != core.FormatStandard {
		return false, nil
	}
	if e.Secret == "" {
		e.Secret = hail.NewSecret().Encode()
		return true, nil
	}
	if _, err := hail.ParseSecret(e.Secret); err != nil {
		return false, core.Invalid("secret", "must be a Standard Webhooks secret, whsec_ and base64")
	}
	return false, nil
}

func (a *API) createAlert(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	e := core.AlertEndpoint{Format: core.FormatStandard}
	if err := decode(r, &e); err != nil {
		return err
	}
	if err := e.Validate(); err != nil {
		return fail(err)
	}
	generated, err := checkSecret(&e)
	if err != nil {
		return fail(err)
	}
	if err := a.store.CreateAlertEndpoint(r.Context(), &e); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "create", "alert", e.ID.String(), map[string]any{"name": e.Name, "format": e.Format})
	body := map[string]any{"endpoint": viewAlert(e)}
	if generated {
		body["secret"] = e.Secret
	}
	return reply(w, http.StatusCreated, body)
}

func (a *API) getAlert(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	e, err := a.alert(r)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, viewAlert(e))
}

func (a *API) updateAlert(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	e, err := a.alert(r)
	if err != nil {
		return fail(err)
	}
	data, err := readBody(r)
	if err != nil {
		return err
	}
	present := members(data)
	if present["events"] {
		e.Events = nil
	}
	id, created, format := e.ID, e.CreatedAt, e.Format
	if err := json.Unmarshal(data, &e, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	e.ID, e.CreatedAt = id, created
	if e.Format != format && !present["secret"] {
		e.Secret = "" // a secret means something else in another format
	}
	if err := e.Validate(); err != nil {
		return fail(err)
	}
	generated, err := checkSecret(&e)
	if err != nil {
		return fail(err)
	}
	if err := a.store.UpdateAlertEndpoint(r.Context(), &e); err != nil {
		return fail(err)
	}
	changes := map[string]any{"name": e.Name}
	for k := range present {
		changes["set_"+k] = true
	}
	a.changed(r.Context(), p, "update", "alert", e.ID.String(), changes)
	body := map[string]any{"endpoint": viewAlert(e)}
	if generated {
		body["secret"] = e.Secret
	}
	return reply(w, http.StatusOK, body)
}

func (a *API) deleteAlert(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	e, err := a.alert(r)
	if err != nil {
		return fail(err)
	}
	if err := a.store.DeleteAlertEndpoint(r.Context(), e.ID); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "delete", "alert", e.ID.String(), map[string]any{"name": e.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testAlert sends a test alert at once and says what came of it.
func (a *API) testAlert(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	e, err := a.alert(r)
	if err != nil {
		return fail(err)
	}
	if a.alerts == nil {
		return badRequest("alerts are off (alerts.disabled)")
	}
	if err := a.alerts.SendTest(r.Context(), e); err != nil {
		return reply(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
	}
	return reply(w, http.StatusOK, map[string]any{"ok": true})
}
