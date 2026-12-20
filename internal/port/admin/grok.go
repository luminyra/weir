package admin

import (
	"errors"
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// startGrok starts a device authorization for a Grok provider. The member
// opens authorization_url, approves with their Grok account, then
// completes it.
func (a *API) startGrok(w http.ResponseWriter, r *http.Request, p *inference.Principal, v providers.View) error {
	if a.grok == nil {
		return badRequest("Grok device authorization is unavailable")
	}
	if err := decode(r, &struct{}{}); err != nil {
		return err
	}
	d, err := a.grok.Begin(r.Context(), p.Member.ID, v.ID, v.Name)
	if err != nil {
		return fail(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusOK, map[string]any{"authorization_url": d.URL, "verification_uri": d.VerificationURI,
		"user_code": d.UserCode, "expires_in": d.ExpiresIn, "interval": d.Interval})
}

// completeGrok asks once whether the member approved: 202 with
// {"status":"pending"} while they have not, the new credential once they
// have. The body may name the credential and set its pacing.
func (a *API) completeGrok(w http.ResponseWriter, r *http.Request, p *inference.Principal, v providers.View) error {
	if a.grok == nil {
		return badRequest("Grok device authorization is unavailable")
	}
	var ch providers.CredentialChange
	if r.ContentLength != 0 {
		if err := decode(r, &ch); err != nil {
			return err
		}
	}
	if ch.Secret != nil {
		return badRequest("a Grok account is linked by device authorization, not a secret")
	}
	grant, err := a.grok.Complete(r.Context(), p.Member.ID, v.ID, v.Name)
	if errors.Is(err, upstream.ErrAuthorizationPending) {
		w.Header().Set("Cache-Control", "no-store")
		return reply(w, http.StatusAccepted, map[string]string{"status": "pending"})
	}
	if err != nil {
		return fail(err)
	}
	c, err := a.svc.Providers.LinkShared(r.Context(), actorOf(p), v.ID, ch, grant)
	if err != nil {
		return fail(err)
	}
	w.Header().Set("Cache-Control", "no-store")
	return reply(w, http.StatusCreated, c)
}
