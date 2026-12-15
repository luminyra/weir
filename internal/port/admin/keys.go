package admin

import (
	"net/http"
	"time"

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
	ExpiresAt   *time.Time `json:"expires_at"`
}

type keyPatch struct {
	Inherit   bool      `json:"inherit"`
	Name      *string   `json:"name"`
	Project   *string   `json:"project"` // "" clears
	Admin     *bool     `json:"admin"`
	Allowed   *[]string `json:"allowed"`
	RPM       *int      `json:"rpm"`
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
	in := apps.Issue{Member: req.Member, Project: req.Project, Application: req.Application, Name: req.Name, Admin: req.Admin, Allowed: req.Allowed, RPM: req.RPM, ExpiresAt: req.ExpiresAt}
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
	in := apps.Patch{Name: patch.Name, Project: patch.Project, Admin: patch.Admin, RPM: patch.RPM, Allowed: patch.Allowed, Inherit: patch.Inherit,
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
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "keys", list)
}
