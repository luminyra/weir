// Package members manages who may use weir: members, the projects that
// group their spending, and the first admin of a new installation.
//
// Each change is a writ command in a file of its own (create_member.go,
// update_member.go, ...): an input that embeds changes.Actor and
// validates itself, and a handler that writes through the [Repository]
// and raises the change with changes.Raise. [Service] builds the commands
// once, in the layers that package changes describes, so that a change
// and its audit entry commit in one transaction; its methods are what the
// admin API calls. Queries read the repository directly.
package members

import (
	"context"
	"errors"
	"strings"
	"sync"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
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
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  commands
}

type commands struct {
	createMember  writ.Command[CreateMember, access.Member]
	updateMember  writ.Command[UpdateMember, access.Member]
	updateProfile writ.Command[UpdateProfile, access.Member]
	deleteMember  writ.Command[DeleteMember, struct{}]
	createProject writ.Command[CreateProject, access.Project]
	updateProject writ.Command[UpdateProject, access.Project]
	deleteProject writ.Command[DeleteProject, struct{}]
}

// commands builds the commands on first use, once the fields are set.
func (s *Service) commands() *commands {
	s.once.Do(func() {
		chain := func(admin bool, extra ...writ.Layer) []writ.Layer {
			l := append([]writ.Layer{}, s.Layers...)
			l = append(l, changes.Refusals())
			if admin {
				l = append(l, changes.AdminOnly())
			}
			l = append(l, extra...)
			return append(l, writ.Validate(), s.Changes.Commit())
		}
		layers := func(extra ...writ.Layer) []writ.Layer { return chain(true, extra...) }
		forget := writ.Middleware(func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
			err := next(ctx)
			if err == nil {
				s.forgetKeys()
			}
			return err
		})
		ward := writ.Middleware(func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
			if s.Ward {
				return ErrWardMembers
			}
			return next(ctx)
		})
		s.cmd = commands{
			createMember: writ.NewCommand("members.CreateMember", createMember{s.Repo}, layers(ward)...),
			updateMember: writ.NewCommand("members.UpdateMember", updateMember{s.Repo}, layers(forget)...),
			// Anyone signed in may edit their own profile.
			updateProfile: writ.NewCommand("members.UpdateProfile", updateProfile{s.Repo}, chain(false, forget)...),
			deleteMember:  writ.NewCommand("members.DeleteMember", deleteMember{s.Repo}, layers(forget)...),
			createProject: writ.NewCommand("members.CreateProject", createProject{s.Repo}, layers()...),
			updateProject: writ.NewCommand("members.UpdateProject", updateProject{s.Repo}, layers()...),
			deleteProject: writ.NewCommand("members.DeleteProject", deleteProject{s.Repo}, layers(forget)...),
		}
	})
	return &s.cmd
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
	return memberByRef(ctx, s.Repo, ref)
}

func memberByRef(ctx context.Context, repo Repository, ref string) (access.Member, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return repo.Member(ctx, id)
	}
	return repo.MemberByName(ctx, ref)
}

// CreateMember adds a member.
func (s *Service) CreateMember(ctx context.Context, actor access.Actor, m access.Member) (access.Member, error) {
	return s.commands().createMember.Handle(ctx, CreateMember{Actor: changes.Actor{By: actor}, Member: m})
}

// UpdateMember changes the member ref names with edit, which may not
// change its ID, creation time or ward user, and may run more than once.
// Admins cannot disable or demote themselves.
func (s *Service) UpdateMember(ctx context.Context, actor access.Actor, ref string, edit func(*access.Member) error) (access.Member, error) {
	return s.commands().updateMember.Handle(ctx, UpdateMember{Actor: changes.Actor{By: actor}, Ref: ref, Edit: edit})
}

// UpdateProfile changes the actor's own name, email and picture with
// edit, which may run more than once. A member whose sign-in ward keeps
// may change only their picture.
func (s *Service) UpdateProfile(ctx context.Context, actor access.Actor, edit func(*Profile) error) (access.Member, error) {
	return s.commands().updateProfile.Handle(ctx, UpdateProfile{Actor: changes.Actor{By: actor}, Edit: edit})
}

// DeleteMember deletes the member ref names, but not the actor.
func (s *Service) DeleteMember(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().deleteMember.Handle(ctx, DeleteMember{Actor: changes.Actor{By: actor}, Ref: ref})
	return err
}

// Projects lists projects by name.
func (s *Service) Projects(ctx context.Context, q page.Query) (page.Page[access.Project], error) {
	return s.Repo.ProjectsPage(ctx, q)
}

// Project returns a project by ID or name.
func (s *Service) Project(ctx context.Context, ref string) (access.Project, error) {
	return projectByRef(ctx, s.Repo, ref)
}

func projectByRef(ctx context.Context, repo Repository, ref string) (access.Project, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return repo.Project(ctx, id)
	}
	list, err := repo.Projects(ctx)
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
	return s.commands().createProject.Handle(ctx, CreateProject{Actor: changes.Actor{By: actor}, Project: p})
}

// UpdateProject changes the project ref names with edit, which may not
// change its ID or creation time, and may run more than once.
func (s *Service) UpdateProject(ctx context.Context, actor access.Actor, ref string, edit func(*access.Project) error) (access.Project, error) {
	return s.commands().updateProject.Handle(ctx, UpdateProject{Actor: changes.Actor{By: actor}, Ref: ref, Edit: edit})
}

// DeleteProject deletes the project ref names.
func (s *Service) DeleteProject(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().deleteProject.Handle(ctx, DeleteProject{Actor: changes.Actor{By: actor}, Ref: ref})
	return err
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
