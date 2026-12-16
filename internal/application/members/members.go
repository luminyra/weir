// Package members manages who may use weir: members, the projects that
// group their spending, and the first admin of a new installation.
package members

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// Service runs the member and project use cases.
type Service struct {
	Repo Repository
	// Keys is the key cache to clear when a change affects keys; nil
	// when there is none.
	Keys    KeyCache
	Changes Changes
	// Prefix is the prefix of the API keys Bootstrap issues.
	Prefix string
	// Ward is set when ward signs members in: they appear on their first
	// call instead of being created here, and ward says their role.
	Ward bool
}

// ErrWardMembers reports a member created by hand while ward signs
// members in.
var ErrWardMembers = domain.Violation("ward signs weir's members in: a member appears on their first call with a ward token")

// ErrHasAdmin reports that weir already has an admin to bootstrap from.
var ErrHasAdmin = errors.New("weir already has an admin; create more keys with weir admin keys create")

// Members lists members by name.
func (s *Service) Members(ctx context.Context, q page.Query) (page.Page[access.Member], error) {
	return s.Repo.MembersPage(ctx, q)
}

// Member returns a member by ID or name.
func (s *Service) Member(ctx context.Context, ref string) (access.Member, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.Member(ctx, id)
	}
	return s.Repo.MemberByName(ctx, ref)
}

// CreateMember adds a member.
func (s *Service) CreateMember(ctx context.Context, actor access.Actor, m access.Member) (access.Member, error) {
	if s.Ward {
		return m, ErrWardMembers
	}
	m.WardAppID, m.WardUserID = "", ""
	if err := s.Repo.CreateMember(ctx, &m); err != nil {
		return m, err
	}
	s.Changes.Record(ctx, actor, "create", "member", m.ID.String(), map[string]any{"name": m.Name, "role": m.Role, "max_concurrency": m.MaxConcurrency})
	return m, nil
}

// UpdateMember changes the member ref names with edit, which may not
// change its ID or creation time. Admins cannot disable or demote
// themselves.
func (s *Service) UpdateMember(ctx context.Context, actor access.Actor, ref string, edit func(*access.Member) error) (access.Member, error) {
	m, err := s.Member(ctx, ref)
	if err != nil {
		return m, err
	}
	id, created, app, user := m.ID, m.CreatedAt, m.WardAppID, m.WardUserID
	if err := edit(&m); err != nil {
		return m, err
	}
	m.ID, m.CreatedAt, m.WardAppID, m.WardUserID = id, created, app, user
	if m.ID == actor.Member && (m.Disabled || m.Role != access.RoleAdmin) {
		return m, domain.Violation("you cannot disable or demote yourself")
	}
	if err := s.Repo.UpdateMember(ctx, &m); err != nil {
		return m, err
	}
	s.forgetKeys()
	s.Changes.Record(ctx, actor, "update", "member", m.ID.String(), map[string]any{"name": m.Name, "role": m.Role, "disabled": m.Disabled, "max_concurrency": m.MaxConcurrency})
	return m, nil
}

// DeleteMember deletes the member ref names, but not the actor.
func (s *Service) DeleteMember(ctx context.Context, actor access.Actor, ref string) error {
	m, err := s.Member(ctx, ref)
	if err != nil {
		return err
	}
	if m.ID == actor.Member {
		return domain.Violation("you cannot delete yourself")
	}
	if err := s.Repo.DeleteMember(ctx, m.ID); err != nil {
		return err
	}
	s.forgetKeys()
	s.Changes.Record(ctx, actor, "delete", "member", m.ID.String(), map[string]any{"name": m.Name})
	return nil
}

// Projects lists projects by name.
func (s *Service) Projects(ctx context.Context, q page.Query) (page.Page[access.Project], error) {
	return s.Repo.ProjectsPage(ctx, q)
}

// Project returns a project by ID or name.
func (s *Service) Project(ctx context.Context, ref string) (access.Project, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.Project(ctx, id)
	}
	list, err := s.Repo.Projects(ctx)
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

// CreateProject adds a project.
func (s *Service) CreateProject(ctx context.Context, actor access.Actor, p access.Project) (access.Project, error) {
	if err := s.Repo.CreateProject(ctx, &p); err != nil {
		return p, err
	}
	s.Changes.Record(ctx, actor, "create", "project", p.ID.String(), map[string]any{"name": p.Name})
	return p, nil
}

// UpdateProject changes the project ref names with edit, which may not
// change its ID or creation time.
func (s *Service) UpdateProject(ctx context.Context, actor access.Actor, ref string, edit func(*access.Project) error) (access.Project, error) {
	p, err := s.Project(ctx, ref)
	if err != nil {
		return p, err
	}
	id, created := p.ID, p.CreatedAt
	if err := edit(&p); err != nil {
		return p, err
	}
	p.ID, p.CreatedAt = id, created
	if err := s.Repo.UpdateProject(ctx, &p); err != nil {
		return p, err
	}
	s.Changes.Record(ctx, actor, "update", "project", p.ID.String(), map[string]any{"name": p.Name})
	return p, nil
}

// DeleteProject deletes the project ref names.
func (s *Service) DeleteProject(ctx context.Context, actor access.Actor, ref string) error {
	p, err := s.Project(ctx, ref)
	if err != nil {
		return err
	}
	if err := s.Repo.DeleteProject(ctx, p.ID); err != nil {
		return err
	}
	s.forgetKeys()
	s.Changes.Record(ctx, actor, "delete", "project", p.ID.String(), map[string]any{"name": p.Name})
	return nil
}

// ProjectByWard returns the project that stands for a ward organization.
func (s *Service) ProjectByWard(ctx context.Context, organizationID string) (access.Project, error) {
	if organizationID == "" {
		return access.Project{}, domain.ErrNotFound
	}
	return s.Repo.ProjectByWard(ctx, organizationID)
}

// CountAdmins counts the enabled admin members.
func (s *Service) CountAdmins(ctx context.Context) (int64, error) { return s.Repo.CountAdmins(ctx) }

// Bootstrap creates the first admin member and an admin key for them,
// and returns the key, which is shown once. It refuses when weir has an
// admin already.
func (s *Service) Bootstrap(ctx context.Context, name, email string) (string, access.Member, error) {
	n, err := s.CountAdmins(ctx)
	if err != nil {
		return "", access.Member{}, err
	}
	if n > 0 {
		return "", access.Member{}, ErrHasAdmin
	}
	if s.Ward {
		return "", access.Member{}, ErrWardMembers
	}
	raw, rec, err := seal.GenerateAPIKey(s.Prefix)
	if err != nil {
		return "", access.Member{}, err
	}
	m := access.Member{Name: name, Email: email, Role: access.RoleAdmin}
	k := access.Key{ID: rec.ID, Hash: rec.Hash, Name: "bootstrap", Admin: true}
	err = s.Repo.Tx(ctx, func(ctx context.Context) error {
		if err := s.Repo.CreateMember(ctx, &m); err != nil {
			return err
		}
		k.MemberID = m.ID
		return s.Repo.CreateKey(ctx, &k)
	})
	if err != nil {
		return "", access.Member{}, err
	}
	_ = s.Changes.Spread(ctx) // a running weir learns of the member at once
	return raw, m, nil
}

func (s *Service) forgetKeys() {
	if s.Keys != nil {
		s.Keys.ForgetKeys()
	}
}
