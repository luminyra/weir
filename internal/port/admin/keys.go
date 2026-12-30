package admin

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/app"
)

// --- keys ---

type keyRequest struct {
	Application    string     `json:"application"`
	Member         string     `json:"member"`
	Name           string     `json:"name"`
	Project        string     `json:"project"`
	Admin          bool       `json:"admin"`
	EndUsers       bool       `json:"end_users"`
	Allowed        []string   `json:"allowed"`
	RPM            int        `json:"rpm"`
	TPM            int        `json:"tpm"`
	MaxConcurrency int        `json:"max_concurrency"`
	ExpiresAt      *time.Time `json:"expires_at"`
	Disabled       bool       `json:"disabled"`
}

type keyPatch struct {
	Member         *string   `json:"member"`      // ID or name
	Application    *string   `json:"application"` // ID or name; "" is the default
	Inherit        bool      `json:"inherit"`
	Name           *string   `json:"name"`
	Project        *string   `json:"project"` // "" clears
	Admin          *bool     `json:"admin"`
	EndUsers       *bool     `json:"end_users"`
	Allowed        *[]string `json:"allowed"`
	RPM            *int      `json:"rpm"`
	TPM            *int      `json:"tpm"`
	MaxConcurrency *int      `json:"max_concurrency"`
	ExpiresAt      *string   `json:"expires_at"` // "" clears
	Revoked        *bool     `json:"revoked"`
	Disabled       *bool     `json:"disabled"` // true turns the key off, false on again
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
	in := apps.Issue{Member: req.Member, Project: req.Project, Application: req.Application, Name: req.Name, Admin: req.Admin, EndUsers: req.EndUsers, Allowed: req.Allowed, RPM: req.RPM, TPM: req.TPM, MaxConcurrency: req.MaxConcurrency, ExpiresAt: req.ExpiresAt, Disabled: req.Disabled}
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
	var patch keyPatch
	if err := decode(r, &patch); err != nil {
		return err
	}
	in := apps.Patch{Member: patch.Member, Application: patch.Application, Name: patch.Name, Project: patch.Project, Admin: patch.Admin, EndUsers: patch.EndUsers, RPM: patch.RPM, TPM: patch.TPM, MaxConcurrency: patch.MaxConcurrency, Allowed: patch.Allowed, Inherit: patch.Inherit,
		Revoked: patch.Revoked, Disabled: patch.Disabled, SetExpiry: patch.ExpiresAt != nil}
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

// myKeyOptions says what a key the caller makes for themselves may have:
// the routes the default application grants, and the highest rates. One who may
// make none has no routes.
func (a *API) myKeyOptions(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	granted, err := a.svc.AppQueries.Get(r.Context(), app.DefaultID.String())
	if err != nil {
		return fail(err)
	}
	names, err := a.svc.Routes.Names(r.Context())
	if err != nil {
		return fail(err)
	}
	models := slices.DeleteFunc(names, func(n string) bool { return !a.svc.Keys.MayIssueOwn(p.Member) || !granted.Allows(n) })
	return reply(w, http.StatusOK, map[string]any{"models": models, "default_rpm": a.svc.Keys.DefaultRPM, "default_tpm": a.svc.Keys.DefaultTPM})
}

// createMyKey makes a key for the member signed in at ward.
func (a *API) createMyKey(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if p.Ward == nil {
		return errs.New("not signed in at ward", trans.Status(trans.PermissionDenied), errs.Public.Attr("sign in with ward to make keys for yourself"))
	}
	var req ownKeyRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	in := apps.Issue{Application: req.Application, Project: req.Project, Name: req.Name, Allowed: req.Allowed, RPM: req.RPM, TPM: req.TPM, ExpiresAt: req.ExpiresAt}
	raw, k, err := a.svc.Keys.IssueOwn(r.Context(), actorOf(p), p.Member, p.Ward.OrganizationID, in)
	if errors.Is(err, apps.ErrNoSelfService) {
		return errs.Wrap(err, "make a key", trans.Status(trans.PermissionDenied), errs.Public.Attr("only an administrator makes keys here; ask one for a key"))
	}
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
