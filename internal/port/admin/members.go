package admin

import (
	"errors"
	"net/http"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// --- members ---

// memberView is a member, and whether weir takes their user for deleted at
// ward: then they cannot sign in, turned on or not.
type memberView struct {
	access.Member

	WardDeleted bool `json:"ward_deleted"`
}

func (a *API) listMembers(w http.ResponseWriter, r *http.Request, _ *inference.Principal) error {
	q, err := pageQuery(r)
	if err != nil {
		return err
	}
	list, err := a.svc.Members.Members(r.Context(), q)
	if err != nil {
		return fail(err)
	}
	ids := make([]uuid.UUID, len(list.Items))
	for i, m := range list.Items {
		ids[i] = m.ID
	}
	gone, err := a.svc.Members.WardDeleted(r.Context(), ids...)
	if err != nil {
		return fail(err)
	}
	return replyPage(w, "members", page.Map(list, func(m access.Member) memberView { return memberView{m, gone[m.ID]} }))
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
	gone, err := a.svc.Members.WardDeleted(r.Context(), m.ID)
	if err != nil {
		return fail(err)
	}
	return reply(w, http.StatusOK, memberView{m, gone[m.ID]})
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

// readmitMember lets the user of a member in again whom weir takes for deleted
// at ward. The body has to say that this is meant.
func (a *API) readmitMember(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if !in.Confirm {
		return fail(domain.Invalid("confirm", "must be true: weir forgets that ward deleted this user, so that they can sign in and make keys again"))
	}
	m, err := a.svc.Members.ReadmitMember(r.Context(), actorOf(p), r.PathValue("id"))
	if errors.Is(err, members.ErrWardSilent) {
		return errs.Wrap(err, "readmit member", trans.Status(trans.Unavailable), errs.Public.Attr(members.ErrWardSilent.Error()))
	}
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
