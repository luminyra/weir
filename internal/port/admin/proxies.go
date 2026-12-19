package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// --- proxies ---

func (a *API) listProxies(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.Providers.Proxies(r.Context())
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"proxies": list})
}

func (a *API) createProxy(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var px upstream.Proxy
	if err := decode(r, &px); err != nil {
		return err
	}
	v, err := a.svc.Providers.CreateProxy(r.Context(), actorOf(p), px)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, v)
}

func (a *API) getProxy(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	v, err := a.svc.Providers.GetProxy(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) updateProxy(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, err := a.svc.Providers.UpdateProxy(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) deleteProxy(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Providers.DeleteProxy(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// testProxy tests a saved proxy and records the result.
func (a *API) testProxy(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	c, err := a.svc.Providers.TestProxy(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, c)
}

// testNewProxy tests a proxy given in the body, before it is saved.
func (a *API) testNewProxy(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	var px upstream.Proxy
	if err := decode(r, &px); err != nil {
		return err
	}
	if px.Name == "" {
		px.Name = "test"
	}
	c, err := a.svc.Providers.TestProxyURL(r.Context(), px)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, c)
}
