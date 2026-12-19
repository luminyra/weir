package admin

import (
	"errors"
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// --- providers ---

func (a *API) listProviders(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Providers.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "providers", list)
}

func (a *API) createProvider(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var prov upstream.Provider
	if err := decode(r, &prov); err != nil {
		return err
	}
	v, err := a.svc.Providers.Create(r.Context(), actorOf(p), prov)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, v)
}

func (a *API) getProvider(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	v, err := a.svc.Providers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) updateProvider(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	v, err := a.svc.Providers.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Providers.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	var req providers.Test
	if err := decode(r, &req); err != nil {
		return err
	}
	results, err := a.svc.Providers.Test(r.Context(), r.PathValue("id"), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"results": results})
}

// upstreamModels asks a provider's upstream for its models, saving
// nothing.
func (a *API) upstreamModels(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.Providers.UpstreamModels(r.Context(), r.PathValue("id"), r.URL.Query().Get("credential"))
	if ue, ok := errors.AsType[*providers.UpstreamError](err); ok {
		return badGateway(ue.Message)
	}
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"models": list})
}

// --- quotas ---

// allQuotas lists the quotas of every provider that has a quota source.
func (a *API) allQuotas(w http.ResponseWriter, _ *http.Request, _ *inference.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"quotas": a.svc.Providers.Quotas()})
}

// providerQuota lists the quotas of one provider's credentials.
func (a *API) providerQuota(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.Providers.ProviderQuotas(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"quotas": list})
}

// refreshQuota reads a provider's quotas now.
func (a *API) refreshQuota(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.Providers.RefreshQuotas(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"quotas": list})
}

// --- credentials ---

func (a *API) listCredentials(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	list, err := a.svc.Providers.Credentials(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"credentials": list})
}

func (a *API) createCredential(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var req providers.CredentialChange
	if err := decode(r, &req); err != nil {
		return err
	}
	c, err := a.svc.Providers.CreateCredential(r.Context(), actorOf(p), r.PathValue("id"), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, c)
}

func (a *API) getCredential(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	c, err := a.svc.Providers.Credential(r.Context(), r.PathValue("id"), r.PathValue("cred"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, c)
}

func (a *API) updateCredential(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var req providers.CredentialChange
	if err := decode(r, &req); err != nil {
		return err
	}
	c, err := a.svc.Providers.UpdateCredential(r.Context(), actorOf(p), r.PathValue("id"), r.PathValue("cred"), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, c)
}

func (a *API) deleteCredential(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Providers.DeleteCredential(r.Context(), actorOf(p), r.PathValue("id"), r.PathValue("cred")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) presets(w http.ResponseWriter, _ *http.Request, _ *inference.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"presets": a.svc.Providers.Presets()})
}
