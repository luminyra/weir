package admin

import (
	"net/http"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/inference"
)

// --- keys ---

type keyRequest struct {
	Application string     `json:"application"`
	Member      string     `json:"member"`
	Name        string     `json:"name"`
	Project     string     `json:"project"`
	Admin       bool       `json:"admin"`
	Allowed     []string   `json:"allowed"`
	RPM         int        `json:"rpm"`
	TPM         int        `json:"tpm"`
	ExpiresAt   *time.Time `json:"expires_at"`
}

type keyPatch struct {
	Inherit   bool      `json:"inherit"`
	Name      *string   `json:"name"`
	Project   *string   `json:"project"` // "" clears
	Admin     *bool     `json:"admin"`
	Allowed   *[]string `json:"allowed"`
	RPM       *int      `json:"rpm"`
	TPM       *int      `json:"tpm"`
	ExpiresAt *string   `json:"expires_at"` // "" clears
	Revoked   *bool     `json:"revoked"`
}

func (a *API) listKeys(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Keys.List(r.Context(), r.URL.Query().Get("member"), r.URL.Query().Get("application"), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "keys", list)
}

func (a *API) createKey(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var req keyRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if a.private != nil {
		if req.Member != "" && req.Member != a.private.Owner.Name && req.Member != a.private.Owner.ID.String() {
			return badRequest("invalid private member")
		}
		req.Member = a.private.Owner.Name
	}
	in := apps.Issue{Member: req.Member, Project: req.Project, Application: req.Application, Name: req.Name, Admin: req.Admin, Allowed: req.Allowed, RPM: req.RPM, TPM: req.TPM, ExpiresAt: req.ExpiresAt}
	raw, k, err := a.svc.Keys.Issue(r.Context(), actorOf(p), in)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, map[string]any{"key": raw, "record": k})
}

func (a *API) getKey(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	k, err := a.svc.Keys.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, k)
}

func (a *API) updateKey(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if a.private != nil && r.PathValue("id") == a.private.BootstrapKey {
		return badRequest("cannot edit the workspace ownership key")
	}
	var patch keyPatch
	if err := decode(r, &patch); err != nil {
		return err
	}
	in := apps.Patch{Name: patch.Name, Project: patch.Project, Admin: patch.Admin, RPM: patch.RPM, TPM: patch.TPM, Allowed: patch.Allowed, Inherit: patch.Inherit,
		Revoked: patch.Revoked, SetExpiry: patch.ExpiresAt != nil}
	if patch.ExpiresAt != nil && *patch.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, *patch.ExpiresAt)
		if err != nil {
			return badRequest("expires_at must be RFC 3339")
		}
		in.ExpiresAt = &t
	}
	k, err := a.svc.Keys.Update(r.Context(), actorOf(p), r.PathValue("id"), in, a.now())
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, k)
}

func (a *API) deleteKey(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	id := r.PathValue("id")
	if a.private != nil && id == a.private.BootstrapKey {
		return badRequest("cannot delete the workspace ownership key")
	}
	if err := a.svc.Keys.Delete(r.Context(), actorOf(p), id); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) myKeys(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Keys.Own(r.Context(), p.Member.ID, p.Key.ApplicationID, q)
	if p.Ward != nil {
		list, err = a.svc.Keys.Mine(r.Context(), p.Member.ID, q)
	}
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "keys", list)
}

type ownKeyRequest struct {
	Application string     `json:"application"`
	Name        string     `json:"name"`
	Project     string     `json:"project"`
	Allowed     []string   `json:"allowed"`
	RPM         int        `json:"rpm"`
	TPM         int        `json:"tpm"`
	ExpiresAt   *time.Time `json:"expires_at"`
}

// createMyKey makes a key for the member signed in with ward.
func (a *API) createMyKey(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if p.Ward == nil {
		return errs.New("not signed in with ward", trans.Status(trans.PermissionDenied), errs.Public.Attr("sign in with a ward access token to make keys for yourself"))
	}
	var req ownKeyRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	in := apps.Issue{Application: req.Application, Project: req.Project, Name: req.Name, Allowed: req.Allowed, RPM: req.RPM, TPM: req.TPM, ExpiresAt: req.ExpiresAt}
	raw, k, err := a.svc.Keys.IssueOwn(r.Context(), actorOf(p), p.Member, p.Ward.OrganizationID, in)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, map[string]any{"key": raw, "record": k})
}

// revokeMyKey revokes a key of the caller's.
func (a *API) revokeMyKey(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	k, err := a.svc.Keys.RevokeOwn(r.Context(), actorOf(p), p.Member.ID, r.PathValue("id"), a.now())
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, k)
}
