package members

import (
	"context"
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// memory keeps members, projects and keys in maps, and records the
// changes and cache flushes the service makes.
type memory struct {
	members  map[uuid.UUID]access.Member
	projects map[uuid.UUID]access.Project
	keys     []access.Key
	changes  []string
	spread   int
	forgot   int
	fail     error
}

func newMemory() *memory {
	return &memory{members: map[uuid.UUID]access.Member{}, projects: map[uuid.UUID]access.Project{}}
}

func (m *memory) Member(_ context.Context, id uuid.UUID) (access.Member, error) {
	if v, ok := m.members[id]; ok {
		return v, nil
	}
	return access.Member{}, domain.ErrNotFound
}

func (m *memory) MemberByName(_ context.Context, name string) (access.Member, error) {
	for _, v := range m.members {
		if strings.EqualFold(v.Name, name) {
			return v, nil
		}
	}
	return access.Member{}, domain.ErrNotFound
}

func (m *memory) MembersPage(context.Context, page.Query) (page.Page[access.Member], error) {
	var out page.Page[access.Member]
	for _, v := range m.members {
		out.Items = append(out.Items, v)
	}
	return out, nil
}

func (m *memory) CreateMember(_ context.Context, v *access.Member) error {
	if err := v.Validate(); err != nil {
		return err
	}
	if m.fail != nil {
		return m.fail
	}
	v.ID = uuid.NewV7()
	m.members[v.ID] = *v
	return nil
}

func (m *memory) UpdateMember(_ context.Context, v *access.Member) error {
	if err := v.Validate(); err != nil {
		return err
	}
	m.members[v.ID] = *v
	return nil
}

func (m *memory) DeleteMember(_ context.Context, id uuid.UUID) error {
	delete(m.members, id)
	return nil
}

func (m *memory) CountAdmins(context.Context) (int64, error) {
	var n int64
	for _, v := range m.members {
		if v.Role == access.RoleAdmin && !v.Disabled {
			n++
		}
	}
	return n, m.fail
}

func (m *memory) Project(_ context.Context, id uuid.UUID) (access.Project, error) {
	if v, ok := m.projects[id]; ok {
		return v, nil
	}
	return access.Project{}, domain.ErrNotFound
}

func (m *memory) ProjectByWard(_ context.Context, org string) (access.Project, error) {
	for _, v := range m.projects {
		if v.WardOrganizationID == org {
			return v, nil
		}
	}
	return access.Project{}, domain.ErrNotFound
}

func (m *memory) Projects(context.Context) ([]access.Project, error) {
	var out []access.Project
	for _, v := range m.projects {
		out = append(out, v)
	}
	return out, m.fail
}

func (m *memory) ProjectsPage(ctx context.Context, _ page.Query) (page.Page[access.Project], error) {
	list, err := m.Projects(ctx)
	return page.Page[access.Project]{Items: list}, err
}

func (m *memory) CreateProject(_ context.Context, p *access.Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.ID = uuid.NewV7()
	m.projects[p.ID] = *p
	return nil
}

func (m *memory) UpdateProject(_ context.Context, p *access.Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	m.projects[p.ID] = *p
	return nil
}

func (m *memory) DeleteProject(_ context.Context, id uuid.UUID) error {
	delete(m.projects, id)
	return nil
}

func (m *memory) CreateKey(_ context.Context, k *access.Key) error {
	m.keys = append(m.keys, *k)
	return nil
}

func (m *memory) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *memory) ForgetKey(string) { m.forgot++ }
func (m *memory) ForgetKeys()      { m.forgot++ }

func (m *memory) Record(_ context.Context, _ access.Actor, action, resource, _ string, _ map[string]any) {
	m.changes = append(m.changes, action+" "+resource)
}

func (m *memory) Spread(context.Context) error {
	m.spread++
	return nil
}

func newService() (*Service, *memory) {
	m := newMemory()
	return &Service{Repo: m, Keys: m, Changes: m, Prefix: "weir"}, m
}

func TestMembers(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	root, err := s.CreateMember(ctx, access.Actor{}, access.Member{Name: "root", Role: access.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	actor := access.Actor{Member: root.ID, Admin: true}
	alice, err := s.CreateMember(ctx, actor, access.Member{Name: "alice", Role: access.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMember(ctx, actor, access.Member{Name: "", Role: access.RoleMember}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("blank name: %v", err)
	}
	if got, err := s.Member(ctx, alice.ID.String()); err != nil || got.Name != "alice" {
		t.Errorf("by ID %+v %v", got, err)
	}
	if got, err := s.Member(ctx, "ALICE"); err != nil || got.ID != alice.ID {
		t.Errorf("by name %+v %v", got, err)
	}
	if list, err := s.Members(ctx, page.Query{}); err != nil || len(list.Items) != 2 {
		t.Errorf("list %+v %v", list, err)
	}

	// edit cannot change the ID.
	updated, err := s.UpdateMember(ctx, actor, "alice", func(v *access.Member) error {
		v.ID, v.Email = uuid.NewV7(), "alice@example.com"
		return nil
	})
	if err != nil || updated.ID != alice.ID || m.members[alice.ID].Email != "alice@example.com" {
		t.Errorf("update %+v %v", updated, err)
	}
	bad := errors.New("bad body")
	if _, err := s.UpdateMember(ctx, actor, "alice", func(*access.Member) error { return bad }); err != bad {
		t.Errorf("edit error %v", err)
	}
	if _, err := s.UpdateMember(ctx, actor, "nobody", nil); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	// An admin cannot lock themselves out.
	_, err = s.UpdateMember(ctx, actor, "root", func(v *access.Member) error { v.Role = access.RoleMember; return nil })
	if !errors.Is(err, domain.ErrInvalid) || err.Error() != "you cannot disable or demote yourself" {
		t.Errorf("demote self %v", err)
	}
	if err := s.DeleteMember(ctx, actor, "root"); err == nil || err.Error() != "you cannot delete yourself" {
		t.Errorf("delete self %v", err)
	}
	if err := s.DeleteMember(ctx, actor, "nobody"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete unknown %v", err)
	}
	if err := s.DeleteMember(ctx, actor, alice.ID.String()); err != nil {
		t.Fatal(err)
	}
	want := []string{"create member", "create member", "update member", "delete member"}
	if strings.Join(m.changes, ",") != strings.Join(want, ",") || m.forgot != 2 {
		t.Errorf("changes %v, forgot %d", m.changes, m.forgot)
	}
}

func TestProjects(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	actor := access.Actor{Member: uuid.NewV7()}
	p, err := s.CreateProject(ctx, actor, access.Project{Name: "search"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, actor, access.Project{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("blank %v", err)
	}
	if got, err := s.Project(ctx, "SEARCH"); err != nil || got.ID != p.ID {
		t.Errorf("by name %+v %v", got, err)
	}
	if got, err := s.Project(ctx, p.ID.String()); err != nil || got.Name != "search" {
		t.Errorf("by ID %+v %v", got, err)
	}
	if _, err := s.Project(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	got, err := s.UpdateProject(ctx, actor, "search", func(v *access.Project) error { v.Description = "web"; return nil })
	if err != nil || got.Description != "web" || got.ID != p.ID {
		t.Errorf("update %+v %v", got, err)
	}
	if _, err := s.UpdateProject(ctx, actor, "search", func(v *access.Project) error { v.Name = ""; return nil }); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid update %v", err)
	}
	if list, err := s.Projects(ctx, page.Query{}); err != nil || len(list.Items) != 1 {
		t.Errorf("list %+v %v", list, err)
	}
	if err := s.DeleteProject(ctx, actor, "search"); err != nil || len(m.projects) != 0 || m.forgot != 1 {
		t.Errorf("delete %v, forgot %d", err, m.forgot)
	}
	m.fail = errors.New("down")
	if _, err := s.Project(ctx, "search"); err != m.fail {
		t.Errorf("failing store %v", err)
	}
}

func TestBootstrap(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	raw, admin, err := s.Bootstrap(ctx, "ops", "ops@example.com")
	if err != nil || !strings.HasPrefix(raw, "weir_") || admin.Role != access.RoleAdmin || m.spread != 1 {
		t.Fatalf("bootstrap %q %+v %v", raw, admin, err)
	}
	if len(m.keys) != 1 || !m.keys[0].Admin || m.keys[0].MemberID != admin.ID {
		t.Errorf("keys %+v", m.keys)
	}
	if _, _, err := s.Bootstrap(ctx, "again", ""); !errors.Is(err, ErrHasAdmin) {
		t.Errorf("second bootstrap %v", err)
	}
	if n, err := s.CountAdmins(ctx); err != nil || n != 1 {
		t.Errorf("admins %d %v", n, err)
	}
	s, m = newService()
	m.fail = errors.New("down")
	if _, _, err := s.Bootstrap(ctx, "ops", ""); err != m.fail {
		t.Errorf("failing store %v", err)
	}
}
