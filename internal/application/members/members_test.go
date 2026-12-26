package members

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

// memory keeps members, projects and keys in maps, and records the
// changes and cache flushes the service makes.
type memory struct {
	members  map[uuid.UUID]access.Member
	projects map[uuid.UUID]access.Project
	keys     []access.Key
	deleted  map[string]time.Time // by ward user
	changes  []string
	spread   int
	forgot   int
	fail     error
	// auditFail fails the audit log, and txs counts transactions.
	auditFail error
	txs       int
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

func (m *memory) LockMember(ctx context.Context, id uuid.UUID) (access.Member, error) {
	return m.Member(ctx, id)
}

func (m *memory) WardDeletion(_ context.Context, _, user string) (time.Time, error) {
	if at, ok := m.deleted[user]; ok {
		return at, nil
	}
	return time.Time{}, domain.ErrNotFound
}

func (m *memory) ForgetWardDeletion(_ context.Context, _, user string, at time.Time) error {
	if got, ok := m.deleted[user]; !ok || !got.Equal(at) {
		return domain.ErrNotFound
	}
	delete(m.deleted, user)
	return nil
}

func (m *memory) WardDeleted(_ context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	return slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { _, gone := m.deleted[m.members[id].WardUserID]; return !gone }), m.fail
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

func (m *memory) UpdateProfile(ctx context.Context, v *access.Member) error {
	return m.UpdateMember(ctx, v)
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

func (m *memory) Tx(ctx context.Context, fn func(context.Context) error) error {
	m.txs++
	return fn(ctx)
}

func (m *memory) ForgetKey(string) { m.forgot++ }
func (m *memory) ForgetKeys()      { m.forgot++ }

func (m *memory) Audit(_ context.Context, e audit.Entry) error {
	if m.auditFail != nil {
		return m.auditFail
	}
	m.changes = append(m.changes, e.Action+" "+e.Resource)
	return nil
}

func (m *memory) Notify(context.Context) error {
	m.spread++
	return nil
}

func newService() (*Service, *memory) {
	m := newMemory()
	return &Service{Repo: m, Keys: m, Changes: &changes.Service{Store: m}, Prefix: "weir"}, m
}

func TestMembers(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	if _, err := s.CreateMember(ctx, access.Actor{}, access.Member{Name: "root", Role: access.RoleAdmin}); !errors.Is(err, writ.ErrForbidden) {
		t.Fatalf("not an admin: %v", err)
	}
	root, err := s.CreateMember(ctx, access.Actor{Admin: true}, access.Member{Name: "root", Role: access.RoleAdmin})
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
	if _, err := s.UpdateMember(ctx, actor, "nobody", func(*access.Member) error { return nil }); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	if _, err := s.UpdateMember(ctx, actor, "alice", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("no edit %v", err)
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
	if strings.Join(m.changes, ",") != strings.Join(want, ",") || m.forgot != 2 || m.spread != len(want) {
		t.Errorf("changes %v, forgot %d, spread %d", m.changes, m.forgot, m.spread)
	}
}

func TestProjects(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	actor := access.Actor{Member: uuid.NewV7(), Admin: true}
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

func TestCommandLayers(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	admin := access.Actor{Member: uuid.NewV7(), Admin: true}

	// Invalid input opens no transaction.
	if _, err := s.CreateProject(ctx, admin, access.Project{}); !errors.Is(err, domain.ErrInvalid) || m.txs != 0 {
		t.Errorf("invalid %v, txs %d", err, m.txs)
	}
	// The audit entry is written in the change's transaction: when it
	// fails, the command fails and nothing is spread.
	m.auditFail = errors.New("audit down")
	if _, err := s.CreateProject(ctx, admin, access.Project{Name: "p"}); err != m.auditFail || m.txs != 1 || m.spread != 0 {
		t.Errorf("audit failure %v, txs %d, spread %d", err, m.txs, m.spread)
	}
	m.auditFail = nil

	// Ward signs members in: none are made by hand.
	s.Ward = true
	if _, err := s.CreateMember(ctx, admin, access.Member{Name: "bob", Role: access.RoleMember}); !errors.Is(err, ErrWardMembers) {
		t.Errorf("ward %v", err)
	}
	// A refusal keeps its message and what it matches.
	if _, err := s.UpdateProject(ctx, admin, "nope", func(*access.Project) error { return nil }); !errors.Is(err, domain.ErrNotFound) || err.Error() != "not found" {
		t.Errorf("refusal %v", err)
	}
}

func TestUpdateProfile(t *testing.T) {
	s, m := newService()
	ctx := t.Context()
	admin := access.Actor{Admin: true}
	alice, err := s.CreateMember(ctx, admin, access.Member{Name: "alice", Role: access.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.CreateMember(ctx, admin, access.Member{Name: "bob", Role: access.RoleMember})
	str := func(s string) *string { return &s }
	self := access.Actor{Member: alice.ID, Name: "alice"}

	// A member who is not an admin edits themselves, and nobody else.
	got, err := s.UpdateProfile(ctx, self, func(p *Profile) error {
		p.Name, p.Avatar = str("Alice"), str("data:image/png;base64,iVBORw0KGgo=")
		return nil
	})
	if err != nil || got.Name != "Alice" || got.Avatar == "" || got.Role != access.RoleMember {
		t.Fatalf("update: %+v %v", got, err)
	}
	if m.members[other.ID].Name != "bob" {
		t.Fatal("another member changed")
	}
	if m.changes[len(m.changes)-1] != "update_profile member" {
		t.Fatalf("changes: %v", m.changes)
	}

	// Removing the picture, and refusing what is no picture.
	if got, err = s.UpdateProfile(ctx, self, func(p *Profile) error { p.Avatar = str(""); return nil }); err != nil || got.Avatar != "" {
		t.Fatalf("remove: %+v %v", got, err)
	}
	if _, err = s.UpdateProfile(ctx, self, func(p *Profile) error { p.Avatar = str("https://example.com/a.png"); return nil }); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("bad avatar: %v", err)
	}
	if _, err = s.UpdateProfile(ctx, self, func(p *Profile) error { p.Name = str(" "); return nil }); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}

	// Without a member there is nobody to edit.
	if _, err = s.UpdateProfile(ctx, access.Actor{}, func(*Profile) error { return nil }); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("no member: %v", err)
	}

	// ward keeps a linked member's name and email; the picture is theirs.
	linked := m.members[alice.ID]
	linked.WardAppID, linked.WardUserID = "app", "u1"
	m.members[alice.ID] = linked
	if _, err = s.UpdateProfile(ctx, self, func(p *Profile) error { p.Email = str("a@example.com"); return nil }); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("linked email: %v", err)
	}
	if _, err = s.UpdateProfile(ctx, self, func(p *Profile) error { p.Avatar = str("data:image/webp;base64,UklGRg=="); return nil }); err != nil {
		t.Fatalf("linked avatar: %v", err)
	}
}
