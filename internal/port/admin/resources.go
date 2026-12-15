package admin

import (
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/toll"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/port/gateway"
)

// --- members ---

func (a *API) listMembers(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.members.Members(r.Context(), q)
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
	m, err := a.members.CreateMember(r.Context(), actorOf(p), m)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, m)
}

func (a *API) getMember(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	m, err := a.members.Member(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) updateMember(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	m, err := a.members.UpdateMember(r.Context(), actorOf(p), r.PathValue("id"), func(m *access.Member) error { return decode(r, m) })
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) deleteMember(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.members.DeleteMember(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- projects ---

func (a *API) listProjects(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.members.Projects(r.Context(), q)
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
	proj, err := a.members.CreateProject(r.Context(), actorOf(p), proj)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, proj)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	proj, err := a.members.Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, proj)
}

func (a *API) updateProject(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	proj, err := a.members.UpdateProject(r.Context(), actorOf(p), r.PathValue("id"), func(proj *access.Project) error { return decode(r, proj) })
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, proj)
}

func (a *API) deleteProject(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.members.DeleteProject(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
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
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.appKeys.List(r.Context(), r.URL.Query().Get("member"), r.URL.Query().Get("application"), q)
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
	in := apps.Issue{Member: req.Member, Project: req.Project, Application: req.Application, Name: req.Name, Admin: req.Admin, Allowed: req.Allowed, RPM: req.RPM, ExpiresAt: req.ExpiresAt}
	raw, k, err := a.appKeys.Issue(r.Context(), actorOf(p), in)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, map[string]any{"key": raw, "record": k})
}

func (a *API) getKey(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	k, err := a.appKeys.Get(r.Context(), r.PathValue("id"))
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
	in := apps.Patch{Name: patch.Name, Project: patch.Project, Admin: patch.Admin, RPM: patch.RPM, Allowed: patch.Allowed, Inherit: patch.Inherit,
		Revoked: patch.Revoked, SetExpiry: patch.ExpiresAt != nil}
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
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- providers ---

func (a *API) listProviders(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.providers.List(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "providers", list)
}

func (a *API) createProvider(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var prov upstream.Provider
	if err := decode(r, &prov); err != nil {
		return err
	}
	v, err := a.providers.Create(r.Context(), actorOf(p), prov)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, v)
}

func (a *API) getProvider(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	v, err := a.providers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) updateProvider(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	v, err := a.providers.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, v)
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.providers.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	var req providers.Test
	if err := decode(r, &req); err != nil {
		return err
	}
	results, err := a.providers.Test(r.Context(), r.PathValue("id"), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"results": results})
}

// --- quotas ---

// allQuotas lists the quotas of every provider that has a quota source.
func (a *API) allQuotas(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"quotas": a.providers.Quotas()})
}

// providerQuota lists the quotas of one provider's credentials.
func (a *API) providerQuota(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	list, err := a.providers.ProviderQuotas(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"quotas": list})
}

// refreshQuota reads a provider's quotas now.
func (a *API) refreshQuota(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	list, err := a.providers.RefreshQuotas(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"quotas": list})
}

// --- credentials ---

func (a *API) listCredentials(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	list, err := a.providers.Credentials(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"credentials": list})
}

func (a *API) createCredential(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var req providers.CredentialChange
	if err := decode(r, &req); err != nil {
		return err
	}
	c, err := a.providers.CreateCredential(r.Context(), actorOf(p), r.PathValue("id"), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, c)
}

func (a *API) getCredential(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	c, err := a.providers.Credential(r.Context(), r.PathValue("id"), r.PathValue("cred"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, c)
}

func (a *API) updateCredential(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var req providers.CredentialChange
	if err := decode(r, &req); err != nil {
		return err
	}
	c, err := a.providers.UpdateCredential(r.Context(), actorOf(p), r.PathValue("id"), r.PathValue("cred"), req)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, c)
}

func (a *API) deleteCredential(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.providers.DeleteCredential(r.Context(), actorOf(p), r.PathValue("id"), r.PathValue("cred")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) presets(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"presets": a.providers.Presets()})
}

// --- routes ---

func (a *API) listRoutes(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.routes.List(r.Context(), q)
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
	rt, err := a.routes.Create(r.Context(), actorOf(p), rt)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, rt)
}

func (a *API) getRoute(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	rt, err := a.routes.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, rt)
}

// routeStatus shows what this instance knows of each target and
// credential of a route: whether it takes requests and how fast it was.
func (a *API) routeStatus(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	rt, list, err := a.routes.Status(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, map[string]any{"route": rt.Name, "strategy": rt.Strategy, "status": list})
}

func (a *API) updateRoute(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	rt, err := a.routes.Update(r.Context(), actorOf(p), r.PathValue("id"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, rt)
}

func (a *API) deleteRoute(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.routes.Delete(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- models ---

func (a *API) listModels(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.routes.Models(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "models", list)
}

func (a *API) unpricedModels(w http.ResponseWriter, _ *http.Request, _ *gateway.Principal) error {
	return reply(w, http.StatusOK, map[string]any{"targets": a.routes.Unpriced()})
}

func (a *API) putModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	var set routes.ModelSettings
	if err := decode(r, &set); err != nil {
		return err
	}
	m, err := a.routes.PutModel(r.Context(), actorOf(p), r.PathValue("name"), set)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

// patchModel changes the settings a body names, keeping the others; a
// model without settings starts empty.
func (a *API) patchModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	m, err := a.routes.PatchModel(r.Context(), actorOf(p), r.PathValue("name"), &bodyPatch{r: r})
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) deleteModel(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if err := a.routes.DeleteModel(r.Context(), actorOf(p), r.PathValue("name")); err != nil {
		return fail(err)
	}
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
		m, err := a.members.Member(r.Context(), ref)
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
		proj, err := a.members.Project(r.Context(), ref)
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
		m, err := a.members.Member(r.Context(), ref)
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
	list, err := a.appKeys.Own(r.Context(), p.Member.ID, p.Key.ApplicationID, q)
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
