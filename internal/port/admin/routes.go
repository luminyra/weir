package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/routing"
)

// --- routes ---

func (a *API) listRoutes(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Routes.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "routes", list)
}

func (a *API) createRoute(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	rt := routing.Route{Sticky: true, Strategy: routing.StrategyPriority}
	if err := decode(r, &rt); err != nil {
		return err
	}
	rt, err := a.svc.Routes.Create(r.Context(), actorOf(p), rt)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, rt)
}

func (a *API) getRoute(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	rt, err := a.svc.Routes.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, rt)
}

// routeStatus shows what this instance knows of each target and
// credential of a route: whether it takes requests and how fast it was.
func (a *API) routeStatus(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	rt, list, err := a.svc.Routes.Status(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	queued := 0
	if depth := a.svc.Routes.QueueDepth; depth != nil {
		queued = depth(rt.ID)
	}
	return reply(w, http.StatusOK, map[string]any{"route": rt.Name, "strategy": rt.Strategy, "status": list,
		"queued": queued, "queue_limit": rt.QueueLimit, "queue_wait_ms": rt.QueueWaitMillis})
}

func (a *API) updateRoute(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	rt, err := a.svc.Routes.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, rt)
}

func (a *API) deleteRoute(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Routes.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- models ---

func (a *API) listModels(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Routes.Models(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "models", list)
}

func (a *API) unpricedModels(w http.ResponseWriter, _ *http.Request, _ *inference.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"targets": a.svc.Routes.Unpriced()})
}

func (a *API) putModel(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var set routes.ModelSettings
	if err := decode(r, &set); err != nil {
		return err
	}
	m, err := a.svc.Routes.PutModel(r.Context(), actorOf(p), r.PathValue("name"), set)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

// patchModel changes the settings a body names, keeping the others; a
// model without settings starts empty.
func (a *API) patchModel(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	m, err := a.svc.Routes.PatchModel(r.Context(), actorOf(p), r.PathValue("name"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) deleteModel(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Routes.DeleteModel(r.Context(), actorOf(p), r.PathValue("name")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
