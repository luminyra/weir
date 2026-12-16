package admin

import (
	"errors"
	"net/http"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/routes"
)

func (a *API) catalogStatus(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	sources, models, err := a.svc.Routes.CatalogStatus(r.Context())
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"sources": sources, "models": models})
}

func (a *API) syncCatalog(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	reports, err := a.svc.Routes.SyncNow(r.Context(), actorOf(p))
	if errors.Is(err, routes.ErrSyncOff) {
		return errs.New("catalog sync is off", trans.Status(trans.FailedPrecondition), errs.Public.Attr("catalog sync is not configured"))
	}
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]any{"sources": reports})
}

// catalogModel shows what weir knows of a model: the synced metadata, the
// admin's override and the price weir charges.
func (a *API) catalogModel(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	m, err := a.svc.Routes.CatalogModel(r.Context(), r.PathValue("name"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

// presetModels lists the built-in models of the provider presets, of one
// when the preset parameter names it, with the price weir charges.
func (a *API) presetModels(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.Routes.PresetModels(r.Context(), r.URL.Query().Get("preset"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"models": list})
}

// applyPresets creates the preset routes of a provider.
func (a *API) applyPresets(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var req routes.ApplyPresets
	if err := decode(r, &req); err != nil {
		return err
	}
	out, err := a.svc.Routes.ApplyPresets(r.Context(), actorOf(p), req)
	if err != nil {
		return fail(err)
	}
	status := http.StatusOK
	if len(out.Created) > 0 {
		status = http.StatusCreated
	}
	return reply(w, status, out)
}
