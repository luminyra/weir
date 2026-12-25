package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

type fakeRepo struct {
	members  []access.Member
	keys     map[uuid.UUID][]string
	audits   []audit.Entry
	failNext error
}

func (r *fakeRepo) MemberByWard(_ context.Context, appID, userID string) (access.Member, error) {
	if err := r.failNext; err != nil {
		r.failNext = nil
		return access.Member{}, err
	}
	for _, m := range r.members {
		if m.WardAppID == appID && m.WardUserID == userID {
			return m, nil
		}
	}
	return access.Member{}, domain.ErrNotFound
}

func (r *fakeRepo) CreateMember(_ context.Context, m *access.Member) error {
	for _, o := range r.members {
		if strings.EqualFold(o.Name, m.Name) {
			return domain.ErrConflict
		}
	}
	r.members = append(r.members, *m)
	return nil
}

func (r *fakeRepo) UpdateMember(_ context.Context, m *access.Member) error {
	for i, o := range r.members {
		if o.ID == m.ID {
			r.members[i] = *m
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeRepo) DisableMember(_ context.Context, id uuid.UUID, _ time.Time, e audit.Entry) ([]string, error) {
	for i, o := range r.members {
		if o.ID == id {
			r.members[i].Disabled = true
			r.audits = append(r.audits, e)
			k := r.keys[id]
			delete(r.keys, id)
			return k, nil
		}
	}
	return nil, domain.ErrNotFound
}

func identity(user string, roles ...string) access.Identity {
	return access.Identity{Issuer: "https://ward.test", AppID: "app", UserID: user, Email: user + "@example.com", Name: user, Roles: roles}
}

func TestSignInCreatesAndRefreshes(t *testing.T) {
	ctx := context.Background()
	repo := &fakeRepo{}
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}}

	m, err := s.SignIn(ctx, identity("ann"))
	if err != nil || m.Role != access.RoleMember || m.WardUserID != "ann" || m.Name != "ann" {
		t.Fatalf("first sign-in = %+v, %v", m, err)
	}
	again, err := s.SignIn(ctx, identity("ann"))
	if err != nil || again.ID != m.ID || len(repo.members) != 1 {
		t.Fatalf("second sign-in = %+v, %v (%d members)", again, err, len(repo.members))
	}
	id := identity("ann", "weir.admin")
	id.Email = "ann@new.example"
	promoted, err := s.SignIn(ctx, id)
	if err != nil || promoted.Role != access.RoleAdmin || promoted.Email != "ann@new.example" || repo.members[0].Role != access.RoleAdmin {
		t.Fatalf("promoted = %+v, %v", promoted, err)
	}
}

func TestSignInNameTaken(t *testing.T) {
	repo := &fakeRepo{members: []access.Member{{ID: uuid.NewV7(), Name: "ann", Role: access.RoleMember}}}
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}}
	m, err := s.SignIn(context.Background(), identity("ann"))
	if err != nil || m.Name != "ann-ann" {
		t.Fatalf("sign-in = %+v, %v", m, err)
	}
	bad := identity("0193b1a2-0000-7000-8000-000000000001")
	bad.Name = "  "
	m, err = s.SignIn(context.Background(), bad)
	if err != nil || m.Name != "ward-0193b1a2-0000-7000-8000-000000000001" {
		t.Fatalf("unnamed sign-in = %+v, %v", m, err)
	}
}

func TestSignInRefused(t *testing.T) {
	ctx := context.Background()
	repo := &fakeRepo{}
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}, MemberRoles: []string{"weir.user"}}
	if _, err := s.SignIn(ctx, identity("bob")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("no role: %v", err)
	}
	if _, err := s.SignIn(ctx, identity("bob", "weir.user")); err != nil {
		t.Fatal(err)
	}
	repo.members[0].Disabled = true
	if _, err := s.SignIn(ctx, identity("bob", "weir.user")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disabled: %v", err)
	}
	repo.failNext = errors.New("db down")
	if _, err := s.SignIn(ctx, identity("bob", "weir.user")); err == nil || errors.Is(err, ErrForbidden) {
		t.Fatalf("db error: %v", err)
	}
}

// tokenOf stands in for ward's verifier: every token is of one identity.
type tokenOf access.Identity

func (t tokenOf) Verify(context.Context, string) (access.Identity, error) {
	return access.Identity(t), nil
}

// A role that only reads usage makes no member, and gives nothing else.
func TestUsageRole(t *testing.T) {
	const reads, admin, user = "weir.usage.read", "weir.admin", "weir.user"
	for name, tt := range map[string]struct {
		roles, members []string
		member, reads  bool
	}{
		"alone":                      {[]string{reads}, nil, false, true},
		"alone, members need a role": {[]string{reads}, []string{user}, false, true},
		"with the role of a member":  {[]string{reads, user}, []string{user}, true, true},
		"with the role of an admin":  {[]string{reads, admin}, nil, true, true},
		"another role, as a member":  {[]string{"viewer"}, nil, true, false},
	} {
		repo := &fakeRepo{}
		id := identity("bill", tt.roles...)
		s := &Service{Repository: repo, Tokens: tokenOf(id), AdminRoles: []string{admin}, MemberRoles: tt.members, UsageRoles: []string{reads}}
		p, err := s.Authenticate(t.Context(), "token")
		if err != nil || p.ReadsUsage != tt.reads || (len(repo.members) == 1) != tt.member || (p.Member.ID != uuid.UUID{}) != tt.member || p.IsAdmin() != slices.Contains(tt.roles, admin) {
			t.Errorf("%s: %+v %v, %d members", name, p, err, len(repo.members))
		}
	}
	repo := &fakeRepo{}
	s := &Service{Repository: repo, Tokens: tokenOf(identity("bill", reads)), UsageRoles: []string{reads}}
	if _, err := s.SignIn(t.Context(), identity("bill")); err != nil {
		t.Fatal(err)
	}
	repo.members[0].Disabled = true
	if _, err := s.Authenticate(t.Context(), "token"); !errors.Is(err, ErrForbidden) {
		t.Errorf("disabled member: %v", err)
	}
}

// An admin-only app lets nobody in but admins, whatever other roles they have
// and whether weir knows them; the other apps are as before.
func TestAdminOnlyApps(t *testing.T) {
	const reads, admin, user = "weir.usage.read", "weir.admin", "weir.user"
	ctx := t.Context()
	repo := &fakeRepo{}
	s := &Service{Repository: repo, AdminRoles: []string{admin}, MemberRoles: []string{user}, UsageRoles: []string{reads}, AdminOnlyApps: []string{"ops"}}
	from := func(app, name string, roles ...string) (*inference.Principal, error) {
		id := identity(name, roles...)
		id.AppID = app
		s.Tokens = tokenOf(id)
		return s.Authenticate(ctx, "token")
	}
	for _, roles := range [][]string{nil, {"till.admin"}, {user}, {reads}, {user, reads}} {
		if _, err := from("ops", "bob", roles...); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), admin) || len(repo.members) != 0 {
			t.Errorf("roles %v: %v, %d members", roles, err, len(repo.members))
		}
	}
	if p, err := from("app", "bob", user); err != nil || p.IsAdmin() || len(repo.members) != 1 {
		t.Errorf("another app: %+v %v", p, err)
	}
	if p, err := from("ops", "eve", admin, reads); err != nil || !p.IsAdmin() || !p.ReadsUsage || len(repo.members) != 2 {
		t.Fatalf("admin: %+v %v", p, err)
	}

	// Who is an admin no more is refused, and their admin keys stop being
	// ones.
	repo.failNext = errors.New("db down")
	if _, err := from("ops", "eve", reads); !errors.Is(err, inference.ErrUnavailable) || repo.members[1].Role != access.RoleAdmin {
		t.Errorf("db error: %v", err)
	}
	for range 2 {
		if _, err := from("ops", "eve", reads); !errors.Is(err, ErrForbidden) || repo.members[1].Role != access.RoleMember {
			t.Errorf("former admin: %v, %+v", err, repo.members[1])
		}
	}
	if p, err := from("ops", "eve", admin); err != nil || !p.IsAdmin() || len(repo.members) != 2 {
		t.Errorf("admin again: %+v %v", p, err)
	}
}

func TestUserChanged(t *testing.T) {
	ctx := context.Background()
	repo := &fakeRepo{keys: map[uuid.UUID][]string{}}
	var revoked []string
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}, KeysRevoked: func(_ context.Context, ids []string) { revoked = append(revoked, ids...) }}
	m, err := s.SignIn(ctx, identity("cy"))
	if err != nil {
		t.Fatal(err)
	}
	repo.keys[m.ID] = []string{"k1", "k2"}

	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "nobody", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy", Email: "cy@new.example"}); err != nil || repo.members[0].Email != "cy@new.example" {
		t.Fatalf("email: %v %+v", err, repo.members[0])
	}
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy", Deleted: true}); err != nil {
		t.Fatal(err)
	}
	if !repo.members[0].Disabled || len(revoked) != 2 || len(repo.audits) != 1 || repo.audits[0].Detail["reason"] != "ward user deleted" {
		t.Fatalf("after delete: %+v revoked=%v audits=%+v", repo.members[0], revoked, repo.audits)
	}
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy", Disabled: true}); err != nil || len(repo.audits) != 1 {
		t.Fatalf("second disable: %v, %d audits", err, len(repo.audits))
	}
	repo.failNext = errors.New("db down")
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy"}); err == nil {
		t.Fatal("db error swallowed")
	}
}
