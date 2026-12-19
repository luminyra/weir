package admin

import (
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/access"
)

// --- members ---

func (a *API) listMembers(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Members.Members(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "members", list)
}

func (a *API) createMember(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	m := access.Member{Role: access.RoleMember}
	if err := decode(r, &m); err != nil {
		return err
	}
	m, err := a.svc.Members.CreateMember(r.Context(), actorOf(p), m)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, m)
}

func (a *API) getMember(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	m, err := a.svc.Members.Member(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) updateMember(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	// The edit runs again if the transaction is retried, so the body is
	// read once and kept.
	body := &bodyPatch{r: r}
	m, err := a.svc.Members.UpdateMember(r.Context(), actorOf(p), r.PathValue("id"), func(m *access.Member) error { return body.Apply(m) })
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, m)
}

func (a *API) deleteMember(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Members.DeleteMember(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- projects ---

func (a *API) listProjects(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Members.Projects(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "projects", list)
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var proj access.Project
	if err := decode(r, &proj); err != nil {
		return err
	}
	proj, err := a.svc.Members.CreateProject(r.Context(), actorOf(p), proj)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusCreated, proj)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	proj, err := a.svc.Members.Project(r.Context(), r.PathValue("id"))
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, proj)
}

func (a *API) updateProject(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	body := &bodyPatch{r: r}
	proj, err := a.svc.Members.UpdateProject(r.Context(), actorOf(p), r.PathValue("id"), func(proj *access.Project) error { return body.Apply(proj) })
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, proj)
}

func (a *API) deleteProject(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	if err := a.svc.Members.DeleteProject(r.Context(), actorOf(p), r.PathValue("id")); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
