package admin

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/toll"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/port/gateway"
)

// --- members ---

func (a *API) member(r *http.Request, ref string) (access.Member, error) {
	if id, ok := parseID(ref); ok {
		return a.store.Member(r.Context(), id)
	}
	return a.store.MemberByName(r.Context(), ref)
}

func (a *API) listMembers(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.MembersPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "members", list)
}

func (a *API) createMember(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	m := access.Member{Role: access.RoleMember}
	if err := decode(r, &m); err != nil {
		return err
	}
	if err := a.store.CreateMember(r.Context(), &m); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "create", "member", m.ID.String(), map[string]any{"name": m.Name, "role": m.Role})
	return reply(w, http.StatusCreated, m)
}

func (a *API) getMember(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	m, err := a.member(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) updateMember(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	m, err := a.member(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	id, created := m.ID, m.CreatedAt
	if err := decode(r, &m); err != nil {
		return err
	}
	m.ID, m.CreatedAt = id, created
	if m.ID == p.Member.ID && (m.Disabled || m.Role != access.RoleAdmin) {
		return badRequest("you cannot disable or demote yourself")
	}
	if err := a.store.UpdateMember(r.Context(), &m); err != nil {
		return fail(err)
	}
	a.gw.ForgetKeys()
	a.changed(r.Context(), p, "update", "member", m.ID.String(), map[string]any{"name": m.Name, "role": m.Role, "disabled": m.Disabled})
	return reply(w, http.StatusOK, m)
}

func (a *API) deleteMember(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	m, err := a.member(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if m.ID == p.Member.ID {
		return badRequest("you cannot delete yourself")
	}
	if err := a.store.DeleteMember(r.Context(), m.ID); err != nil {
		return fail(err)
	}
	a.gw.ForgetKeys()
	a.changed(r.Context(), p, "delete", "member", m.ID.String(), map[string]any{"name": m.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- projects ---

func (a *API) project(r *http.Request, ref string) (access.Project, error) {
	if id, ok := parseID(ref); ok {
		return a.store.Project(r.Context(), id)
	}
	list, err := a.store.Projects(r.Context())
	if err != nil {
		return access.Project{}, err
	}
	for _, p := range list {
		if strings.EqualFold(p.Name, ref) {
			return p, nil
		}
	}
	return access.Project{}, domain.ErrNotFound
}

func (a *API) listProjects(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.ProjectsPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "projects", list)
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var proj access.Project
	if err := decode(r, &proj); err != nil {
		return err
	}
	if err := a.store.CreateProject(r.Context(), &proj); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "create", "project", proj.ID.String(), map[string]any{"name": proj.Name})
	return reply(w, http.StatusCreated, proj)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	proj, err := a.project(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, proj)
}

func (a *API) updateProject(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	proj, err := a.project(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	id, created := proj.ID, proj.CreatedAt
	if err := decode(r, &proj); err != nil {
		return err
	}
	proj.ID, proj.CreatedAt = id, created
	if err := a.store.UpdateProject(r.Context(), &proj); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "update", "project", proj.ID.String(), map[string]any{"name": proj.Name})
	return reply(w, http.StatusOK, proj)
}

func (a *API) deleteProject(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	proj, err := a.project(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if err := a.store.DeleteProject(r.Context(), proj.ID); err != nil {
		return fail(err)
	}
	a.gw.ForgetKeys()
	a.changed(r.Context(), p, "delete", "project", proj.ID.String(), map[string]any{"name": proj.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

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

func (a *API) listKeys(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	var member *uuid.UUID
	if ref := r.URL.Query().Get("member"); ref != "" {
		m, err := a.member(r, ref)
		if err != nil {
			return fail(err)
		}
		member = &m.ID
	}
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	var application *uuid.UUID
	if ref := r.URL.Query().Get("application"); ref != "" {
		item, err := a.appQueries.Get(r.Context(), ref)
		if err != nil {
			return fail(err)
		}
		application = &item.ID
	}
	list, err := a.store.ApplicationKeys(r.Context(), member, application, q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "keys", list)
}

func (a *API) createKey(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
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
	if req.Member == "" {
		return badRequest("member is required")
	}
	m, err := a.member(r, req.Member)
	if err != nil {
		return fail(domain.Invalid("member", "names no member"))
	}
	in := apps.Issue{Member: m.ID, Application: req.Application, Name: req.Name, Admin: req.Admin, Allowed: req.Allowed, RPM: req.RPM, ExpiresAt: req.ExpiresAt}
	if req.Project != "" {
		proj, err := a.project(r, req.Project)
		if err != nil {
			return fail(domain.Invalid("project", "names no project"))
		}
		in.Project = &proj.ID
	}
	raw, k, err := a.appKeys.Issue(r.Context(), actorOf(p), in)
	if err != nil {
		return fail(err)
	}
	a.gw.ForgetKey(k.ID)
	return reply(w, http.StatusCreated, map[string]any{"key": raw, "record": k})
}

func (a *API) getKey(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	k, err := a.store.Key(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, k)
}

func (a *API) updateKey(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if a.private != nil && r.PathValue("id") == a.private.BootstrapKey {
		return badRequest("cannot edit the workspace ownership key")
	}
	var patch keyPatch
	if err := decode(r, &patch); err != nil {
		return err
	}
	in := apps.Patch{Name: patch.Name, Admin: patch.Admin, RPM: patch.RPM, Allowed: patch.Allowed, Inherit: patch.Inherit,
		Revoked: patch.Revoked, SetProject: patch.Project != nil, SetExpiry: patch.ExpiresAt != nil}
	if patch.Project != nil && *patch.Project != "" {
		proj, err := a.project(r, *patch.Project)
		if err != nil {
			return fail(domain.Invalid("project", "names no project"))
		}
		in.Project = &proj.ID
	}
	if patch.ExpiresAt != nil && *patch.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, *patch.ExpiresAt)
		if err != nil {
			return badRequest("expires_at must be RFC 3339")
		}
		in.ExpiresAt = &t
	}
	k, err := a.appKeys.Update(r.Context(), actorOf(p), r.PathValue("id"), in, a.now())
	if err != nil {
		return fail(err)
	}
	a.gw.ForgetKey(k.ID)
	return reply(w, http.StatusOK, k)
}

func (a *API) deleteKey(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	id := r.PathValue("id")
	if a.private != nil && id == a.private.BootstrapKey {
		return badRequest("cannot delete the workspace ownership key")
	}
	if err := a.appKeys.Delete(r.Context(), actorOf(p), id); err != nil {
		return fail(err)
	}
	a.gw.ForgetKey(id)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- providers ---

// providerView is a provider as the API shows it: without its secrets.
type providerView struct {
	upstream.Provider
	HasCredential     bool              `json:"has_credential"`
	ResolvedEndpoints map[string]string `json:"resolved_endpoints,omitempty"`
}

func viewProvider(p upstream.Provider) providerView {
	v := providerView{Provider: p, HasCredential: len(p.Pool()) > 0}
	v.Credential = ""
	v.Credentials = viewCredentials(p.Credentials)
	if eps, err := provider.Endpoints(&p); err == nil {
		v.ResolvedEndpoints = map[string]string{}
		for d, e := range eps {
			v.ResolvedEndpoints[d] = e.Base
		}
	}
	return v
}

// viewCredentials copies credentials without their secrets.
func viewCredentials(list []upstream.Credential) []upstream.Credential {
	if list == nil {
		return nil
	}
	out := slices.Clone(list)
	for i := range out {
		out[i].Secret = ""
	}
	return out
}

func (a *API) providerRef(r *http.Request, ref string) (upstream.Provider, error) {
	if id, ok := parseID(ref); ok {
		return a.store.Provider(r.Context(), id)
	}
	list, err := a.store.Providers(r.Context())
	if err != nil {
		return upstream.Provider{}, err
	}
	for _, p := range list {
		if strings.EqualFold(p.Name, ref) {
			return p, nil
		}
	}
	return upstream.Provider{}, domain.ErrNotFound
}

func (a *API) listProviders(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.ProvidersPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	views := page.Page[providerView]{Items: make([]providerView, len(list.Items)), Next: list.Next}
	for i, p := range list.Items {
		views.Items[i] = viewProvider(p)
	}
	return replyPage(w, "providers", views)
}

func (a *API) createProvider(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var prov upstream.Provider
	if err := decode(r, &prov); err != nil {
		return err
	}
	prov.DisabledBy = ""
	if prov.Disabled {
		prov.DisabledBy = upstream.DisabledAdmin
	}
	for i := range prov.Credentials {
		c := &prov.Credentials[i]
		c.DisabledBy = ""
		if c.Disabled {
			c.DisabledBy = upstream.DisabledAdmin
		}
	}
	if err := prov.Validate(); err != nil {
		return fail(err)
	}
	if _, err := provider.Endpoints(&prov); err != nil {
		return fail(err)
	}
	if err := a.store.CreateProvider(r.Context(), &prov); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "create", "provider", prov.ID.String(), map[string]any{"name": prov.Name, "preset": prov.Preset, "credentials": len(prov.Credentials)})
	return reply(w, http.StatusCreated, viewProvider(prov))
}

func (a *API) getProvider(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, viewProvider(prov))
}

// replaced lists the top-level members of a JSON object body.
func members(data []byte) map[string]bool {
	var m map[string]jsontext.Value
	_ = json.Unmarshal(data, &m)
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

func (a *API) updateProvider(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	data, err := readBody(r)
	if err != nil {
		return err
	}
	present := members(data)
	if present["credentials"] {
		return badRequest("change credentials with /weir/v1/admin/providers/{id}/credentials")
	}
	// Maps are replaced, not merged.
	if present["endpoints"] {
		prov.Endpoints = nil
	}
	if present["headers"] {
		prov.Headers = nil
	}
	if present["options"] {
		prov.Options = nil
	}
	if present["quota"] {
		prov.Quota = nil
	}
	id, created, wasDisabled, disabledBy := prov.ID, prov.CreatedAt, prov.Disabled, prov.DisabledBy
	if err := json.Unmarshal(data, &prov, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	prov.ID, prov.CreatedAt = id, created
	switch {
	case wasDisabled && !prov.Disabled:
		prov.DisabledReason, prov.DisabledBy = "", ""
	case !wasDisabled && prov.Disabled:
		// The prober leaves a provider an admin turned off alone.
		prov.DisabledBy = upstream.DisabledAdmin
	default:
		prov.DisabledBy = disabledBy
	}
	if err := prov.Validate(); err != nil {
		return fail(err)
	}
	if _, err := provider.Endpoints(&prov); err != nil {
		return fail(err)
	}
	err = a.store.Tx(r.Context(), func(ctx context.Context) error {
		if err := a.store.UpdateProvider(ctx, &prov); err != nil {
			return err
		}
		if present["credential"] {
			return a.replaceCredential(ctx, &prov)
		}
		return nil
	})
	if err != nil {
		return fail(err)
	}
	changes := map[string]any{"name": prov.Name}
	for k := range present {
		if k != "credential" {
			changes["set_"+k] = true
		} else {
			changes["credential_changed"] = true
		}
	}
	a.changed(r.Context(), p, "update", "provider", prov.ID.String(), changes)
	switch {
	case wasDisabled && !prov.Disabled:
		a.emit(r.Context(), alert.ProviderRecoveredEvent(prov.Name))
	case !wasDisabled && prov.Disabled:
		a.emit(r.Context(), alert.ProviderDisabledEvent(prov.Name, cmp.Or(prov.DisabledReason, "disabled by "+p.Member.Name)))
	}
	return reply(w, http.StatusOK, viewProvider(prov))
}

// replaceCredential applies a provider update's credential: the secret
// of its only credential, or its first one when it has none; an empty
// secret removes the only credential.
func (a *API) replaceCredential(ctx context.Context, prov *upstream.Provider) error {
	secret := prov.Credential
	prov.Credential = ""
	switch {
	case len(prov.Credentials) > 1:
		return domain.Invalid("credential", fmt.Sprintf("the provider has %d credentials; change one with weir admin providers credentials", len(prov.Credentials)))
	case len(prov.Credentials) == 0 && secret != "":
		c := upstream.Credential{ProviderID: prov.ID, Label: upstream.DefaultCredential, Secret: secret}
		if err := a.store.CreateCredential(ctx, &c); err != nil {
			return err
		}
		prov.Credentials = []upstream.Credential{c}
	case len(prov.Credentials) == 1 && secret == "":
		if err := a.store.DeleteCredential(ctx, prov.Credentials[0].ID); err != nil {
			return err
		}
		prov.Credentials = nil
	case len(prov.Credentials) == 1:
		c := &prov.Credentials[0]
		c.Secret = secret
		if c.Disabled && c.DisabledBy == upstream.DisabledAuto {
			// A new secret is worth trying.
			c.Disabled, c.DisabledReason, c.DisabledBy = false, "", ""
		}
		return a.store.UpdateCredential(ctx, c)
	}
	return nil
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if err := a.store.DeleteProvider(r.Context(), prov.ID); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "delete", "provider", prov.ID.String(), map[string]any{"name": prov.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	var req struct {
		Model      string `json:"model"`
		Dialect    string `json:"dialect"`
		Credential string `json:"credential"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Model == "" {
		return badRequest("model is required")
	}
	results, err := a.gw.Probe(r.Context(), prov, req.Credential, req.Dialect, req.Model, a.client)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"results": results})
}

// --- quotas ---

// allQuotas lists the quotas of every provider that has a quota source.
func (a *API) allQuotas(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"quotas": a.gw.Quotas("")})
}

// providerQuota lists the quotas of one provider's credentials.
func (a *API) providerQuota(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"quotas": a.gw.Quotas(prov.Name)})
}

// refreshQuota reads a provider's quotas now.
func (a *API) refreshQuota(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	if a.readQuota == nil {
		return badRequest("quotas cannot be read here")
	}
	if len(a.readQuota(r.Context(), prov.Name)) == 0 {
		return badRequest("provider " + prov.Name + " has no quota source")
	}
	return reply(w, http.StatusOK, map[string]any{"quotas": a.gw.Quotas(prov.Name)})
}

// --- credentials ---

func (a *API) credentialRef(r *http.Request) (upstream.Provider, upstream.Credential, error) {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return prov, upstream.Credential{}, err
	}
	ref := r.PathValue("cred")
	for _, c := range prov.Credentials {
		if c.ID.String() == ref || strings.EqualFold(c.Label, ref) {
			return prov, c, nil
		}
	}
	return prov, upstream.Credential{}, domain.ErrNotFound
}

func viewCredential(c upstream.Credential) upstream.Credential {
	c.Secret = ""
	return c
}

func (a *API) listCredentials(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	list := viewCredentials(prov.Credentials)
	if list == nil {
		list = []upstream.Credential{}
	}
	return reply(w, http.StatusOK, map[string]any{"credentials": list})
}

type credentialRequest struct {
	Label          *string `json:"label"`
	Secret         *string `json:"secret"`
	Weight         *int    `json:"weight"`
	Disabled       *bool   `json:"disabled"`
	DisabledReason *string `json:"disabled_reason"`
}

func (a *API) createCredential(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	prov, err := a.providerRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	var req credentialRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	c := upstream.Credential{ProviderID: prov.ID}
	if req.Label == nil {
		c.Label = fmt.Sprintf("key-%d", len(prov.Credentials)+1)
	}
	req.apply(&c, p)
	if err := a.store.CreateCredential(r.Context(), &c); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "create", "credential", c.ID.String(), map[string]any{"provider": prov.Name, "label": c.Label})
	return reply(w, http.StatusCreated, viewCredential(c))
}

// apply sets the fields of a request on c, noting who turned it off.
func (req *credentialRequest) apply(c *upstream.Credential, p *gateway.Principal) {
	if req.Label != nil {
		c.Label = *req.Label
	}
	if req.Secret != nil {
		c.Secret = *req.Secret
		if c.Disabled && c.DisabledBy == upstream.DisabledAuto && req.Disabled == nil {
			// A new secret is worth trying.
			c.Disabled, c.DisabledReason, c.DisabledBy = false, "", ""
		}
	}
	if req.Weight != nil {
		c.Weight = *req.Weight
	}
	if req.Disabled != nil {
		switch {
		case *req.Disabled && !c.Disabled:
			c.Disabled, c.DisabledBy, c.DisabledReason = true, upstream.DisabledAdmin, "disabled by "+p.Member.Name
		case !*req.Disabled:
			c.Disabled, c.DisabledBy, c.DisabledReason = false, "", ""
		}
	}
	if req.DisabledReason != nil && c.Disabled {
		c.DisabledReason = *req.DisabledReason
	}
}

func (a *API) getCredential(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	_, c, err := a.credentialRef(r)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, viewCredential(c))
}

func (a *API) updateCredential(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	prov, c, err := a.credentialRef(r)
	if err != nil {
		return fail(err)
	}
	var req credentialRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	wasDisabled := c.Disabled
	req.apply(&c, p)
	if err := a.store.UpdateCredential(r.Context(), &c); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "update", "credential", c.ID.String(), map[string]any{"provider": prov.Name, "label": c.Label,
		"secret_changed": req.Secret != nil, "disabled": c.Disabled})
	switch {
	case wasDisabled && !c.Disabled:
		a.emit(r.Context(), alert.CredentialRecoveredEvent(prov.Name, c.Label))
	case !wasDisabled && c.Disabled:
		a.emit(r.Context(), alert.CredentialDisabledEvent(prov.Name, c.Label, c.DisabledReason))
	}
	return reply(w, http.StatusOK, viewCredential(c))
}

func (a *API) deleteCredential(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	prov, c, err := a.credentialRef(r)
	if err != nil {
		return fail(err)
	}
	if err := a.store.DeleteCredential(r.Context(), c.ID); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "delete", "credential", c.ID.String(), map[string]any{"provider": prov.Name, "label": c.Label})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) presets(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"presets": provider.Presets()})
}

// --- routes ---

func (a *API) routeRef(r *http.Request, ref string) (routing.Route, error) {
	if id, ok := parseID(ref); ok {
		return a.store.Route(r.Context(), id)
	}
	list, err := a.store.Routes(r.Context())
	if err != nil {
		return routing.Route{}, err
	}
	for _, rt := range list {
		if strings.EqualFold(rt.Name, ref) {
			return rt, nil
		}
	}
	return routing.Route{}, domain.ErrNotFound
}

// checkTargets rejects targets that name no provider, and those of an
// embedding or rerank route whose provider has no endpoint for it.
func (a *API) checkTargets(r *http.Request, rt *routing.Route) error {
	list, err := a.store.Providers(r.Context())
	if err != nil {
		return err
	}
	for _, t := range rt.Targets {
		if t.Route != "" {
			continue // checkNesting looks at it
		}
		i := slices.IndexFunc(list, func(p upstream.Provider) bool { return strings.EqualFold(p.Name, t.Provider) })
		if i < 0 {
			return domain.Invalid("targets", "provider "+t.Provider+" does not exist")
		}
		need := ""
		switch rt.Kind {
		case routing.KindEmbedding:
			need = upstream.DialectOpenAI
		case routing.KindRerank:
			need = upstream.EndpointRerank
		}
		if need == "" {
			continue
		}
		eps, err := provider.Endpoints(&list[i])
		if err != nil {
			return err
		}
		if _, ok := eps[need]; !ok {
			return domain.Invalid("targets", "provider "+t.Provider+" has no "+need+" endpoint for "+rt.Kind+" requests")
		}
	}
	return nil
}

// checkNesting rejects a route whose route targets do not exist, are of
// another kind, lead back to it or nest too deep, and a change to a route
// that breaks one of the routes that target it. was is the route's name
// before the change, empty for a new one.
func (a *API) checkNesting(r *http.Request, rt *routing.Route, was string) error {
	list, err := a.store.Routes(r.Context())
	if err != nil {
		return err
	}
	all := make(map[string]*routing.Route, len(list)+1)
	for i := range list {
		if list[i].ID != rt.ID {
			all[strings.ToLower(list[i].Name)] = &list[i]
		}
	}
	all[strings.ToLower(rt.Name)] = rt
	if was != "" && !strings.EqualFold(was, rt.Name) {
		if by := targetedBy(list, was); by != "" {
			return domain.Invalid("name", "route "+by+" targets route "+was+"; change that target first")
		}
	}
	for _, other := range all {
		if err := routing.Nesting(other, all); err != nil {
			return err
		}
	}
	return nil
}

// targetedBy names a route among list with a target that is route name,
// empty when none has.
func targetedBy(list []routing.Route, name string) string {
	for _, rt := range list {
		if slices.ContainsFunc(rt.Targets, func(t routing.Target) bool { return strings.EqualFold(t.Route, name) }) {
			return rt.Name
		}
	}
	return ""
}

func (a *API) listRoutes(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.RoutesPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "routes", list)
}

func (a *API) createRoute(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	rt := routing.Route{Sticky: true, Strategy: routing.StrategyPriority}
	if err := decode(r, &rt); err != nil {
		return err
	}
	if err := rt.Validate(); err != nil {
		return fail(err)
	}
	if err := a.checkTargets(r, &rt); err != nil {
		return fail(err)
	}
	if err := a.checkNesting(r, &rt, ""); err != nil {
		return fail(err)
	}
	if err := a.store.CreateRoute(r.Context(), &rt); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "create", "route", rt.ID.String(), map[string]any{"name": rt.Name, "targets": len(rt.Targets)})
	return reply(w, http.StatusCreated, rt)
}

func (a *API) getRoute(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	rt, err := a.routeRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, rt)
}

// routeStatus shows what this instance knows of each target and
// credential of a route: whether it takes requests and how fast it was.
func (a *API) routeStatus(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	rt, err := a.routeRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	list, ok := a.gw.RouteStatus(rt.Name)
	if !ok {
		return fail(domain.ErrNotFound)
	}
	return reply(w, http.StatusOK, map[string]any{"route": rt.Name, "strategy": rt.Strategy, "status": list})
}

func (a *API) updateRoute(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	rt, err := a.routeRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	id, created, was := rt.ID, rt.CreatedAt, rt.Name
	data, err := readBody(r)
	if err != nil {
		return err
	}
	m := members(data)
	if m["targets"] {
		rt.Targets = nil
	}
	if m["sticky"] && !m["stickiness"] {
		rt.Stickiness = "" // taken from sticky
	}
	if err := json.Unmarshal(data, &rt, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	rt.ID, rt.CreatedAt = id, created
	if err := rt.Validate(); err != nil {
		return fail(err)
	}
	if err := a.checkTargets(r, &rt); err != nil {
		return fail(err)
	}
	if err := a.checkNesting(r, &rt, was); err != nil {
		return fail(err)
	}
	if err := a.store.UpdateRoute(r.Context(), &rt); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "update", "route", rt.ID.String(), map[string]any{"name": rt.Name, "targets": len(rt.Targets)})
	return reply(w, http.StatusOK, rt)
}

func (a *API) deleteRoute(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	rt, err := a.routeRef(r, r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	list, err := a.store.Routes(r.Context())
	if err != nil {
		return fail(err)
	}
	if by := targetedBy(list, rt.Name); by != "" {
		return fail(domain.Invalid("route", "route "+by+" targets route "+rt.Name+"; change that target first"))
	}
	if err := a.store.DeleteRoute(r.Context(), rt.ID); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "delete", "route", rt.ID.String(), map[string]any{"name": rt.Name})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- models ---

func (a *API) listModels(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.ModelsPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "models", list)
}

func (a *API) unpricedModels(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	list := a.gw.Unpriced(a.now())
	if list == nil {
		list = []gateway.UnpricedTarget{}
	}
	return reply(w, http.StatusOK, map[string]any{"targets": list})
}

// modelBody is a model's settings in a request.
type modelBody struct {
	Price           *toll.Price `json:"price"`
	ContextWindow   int         `json:"context_window"`
	MaxOutputTokens int         `json:"max_output_tokens"`
}

func (a *API) putModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var body modelBody
	if err := decode(r, &body); err != nil {
		return err
	}
	m := routing.Model{Name: r.PathValue("name"), Price: body.Price, ContextWindow: body.ContextWindow, MaxOutputTokens: body.MaxOutputTokens}
	return a.saveModel(w, r, p, "put", &m)
}

// patchModel changes the settings a body names, keeping the others; a
// model without settings starts empty.
func (a *API) patchModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	m, err := a.store.Model(r.Context(), r.PathValue("name"))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return fail(err)
	}
	m.Name = r.PathValue("name")
	data, err := readBody(r)
	if err != nil {
		return err
	}
	body := modelBody{Price: m.Price, ContextWindow: m.ContextWindow, MaxOutputTokens: m.MaxOutputTokens}
	if members(data)["price"] {
		body.Price = nil // replaced, not merged
	}
	if err := json.Unmarshal(data, &body, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	m.Price, m.ContextWindow, m.MaxOutputTokens = body.Price, body.ContextWindow, body.MaxOutputTokens
	return a.saveModel(w, r, p, "update", &m)
}

func (a *API) saveModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal, action string, m *routing.Model) error {
	if err := a.store.PutModel(r.Context(), m); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, action, "model", m.Name, map[string]any{"priced": m.Price != nil,
		"context_window": m.ContextWindow, "max_output_tokens": m.MaxOutputTokens})
	return reply(w, http.StatusOK, m)
}

func (a *API) deleteModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	name := r.PathValue("name")
	if err := a.store.DeleteModel(r.Context(), name); err != nil {
		return fail(err)
	}
	a.changed(r.Context(), p, "delete", "model", name, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- usage and audit ---

func (a *API) summary(r *http.Request, member, application *uuid.UUID, def store.GroupBy) ([]store.UsageRow, time.Time, time.Time, error) {
	from, to, err := a.timeRange(r)
	if err != nil {
		return nil, from, to, err
	}
	by := store.GroupBy(r.URL.Query().Get("by"))
	if by == "" {
		by = def
	}
	q := store.UsageQuery{Application: application, From: from, To: to, By: by, Member: member, Session: r.URL.Query().Get("session")}
	if ref := r.URL.Query().Get("member"); ref != "" && member == nil {
		m, err := a.member(r, ref)
		if err != nil {
			return nil, from, to, fail(err)
		}
		q.Member = &m.ID
	}
	if ref := r.URL.Query().Get("application"); ref != "" && application == nil {
		item, err := a.appQueries.Get(r.Context(), ref)
		if err != nil {
			return nil, from, to, fail(err)
		}
		q.Application = &item.ID
	}
	if ref := r.URL.Query().Get("project"); ref != "" {
		proj, err := a.project(r, ref)
		if err != nil {
			return nil, from, to, fail(err)
		}
		q.Project = &proj.ID
	}
	rows, err := a.store.SummarizeUsage(r.Context(), q)
	if err != nil {
		if strings.Contains(err.Error(), store.ErrBadGroup.Error()) {
			return nil, from, to, badRequest("by must be member, application, project, key, route, provider, credential, model, day or session")
		}
		return nil, from, to, err
	}
	st := a.gw.State()
	for i := range rows {
		id, ok := parseID(rows[i].Group)
		if !ok {
			continue
		}
		switch by {
		case store.ByMember:
			if m, ok := st.Member(id); ok {
				rows[i].Name = m.Name
			}
		case store.ByProject:
			if p, ok := st.Project(id); ok {
				rows[i].Name = p.Name
			}
		}
	}
	return rows, from, to, nil
}

func (a *API) usageSummary(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	rows, from, to, err := a.summary(r, nil, nil, store.ByMember)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, usageReply(rows, from, to))
}

func usageReply(rows []store.UsageRow, from, to time.Time) map[string]any {
	var total toll.Amount
	var requests int64
	for _, row := range rows {
		total += row.Cost
		requests += row.Requests
	}
	return map[string]any{"from": from, "to": to, "rows": rows, "total_cost": total, "total_requests": requests}
}

func (a *API) recentUsage(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	var member *uuid.UUID
	if ref := r.URL.Query().Get("member"); ref != "" {
		m, err := a.member(r, ref)
		if err != nil {
			return fail(err)
		}
		member = &m.ID
	}
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	f := store.UsageFilter{Member: member, Session: r.URL.Query().Get("session"), TraceID: r.URL.Query().Get("trace_id")}
	if ref := r.URL.Query().Get("application"); ref != "" {
		item, err := a.appQueries.Get(r.Context(), ref)
		if err != nil {
			return fail(err)
		}
		f.Application = &item.ID
	}
	list, err := a.store.UsagePage(r.Context(), f, q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "requests", list)
}

func (a *API) auditLog(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.AuditPage(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "entries", list)
}

func (a *API) status(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	st := a.gw.State()
	return reply(w, http.StatusOK, map[string]any{
		"routes":   len(st.Routes()),
		"problems": st.Problems,
		"budgets":  a.tracker != nil,
	})
}

// --- self service ---

func (a *API) me(w http.ResponseWriter, _ *http.Request, p *gateway.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"member": p.Member, "key": p.Key, "application": map[string]any{"id": p.Application.ID, "name": p.Application.Name}})
}

func (a *API) myKeys(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.store.ApplicationKeys(r.Context(), &p.Member.ID, &p.Key.ApplicationID, q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "keys", list)
}

func (a *API) myUsage(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	rows, from, to, err := a.summary(r, &p.Member.ID, &p.Key.ApplicationID, store.ByDay)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, usageReply(rows, from, to))
}

func (a *API) myBudgets(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	subjects := p.Key.Subjects()
	out := make([]budgetView, 0, len(subjects))
	for _, s := range subjects {
		v, err := a.budgetView(r, s)
		if err != nil {
			return err
		}
		if len(v.Limits) > 0 {
			out = append(out, v)
		}
	}
	return reply(w, http.StatusOK, map[string]any{"budgets": out})
}
