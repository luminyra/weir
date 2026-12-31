package identity

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

type fakeRepo struct {
	members  []access.Member
	deleted  []string
	keys     map[uuid.UUID][]string
	audits   []audit.Entry
	failNext error
	// before runs once, before the next write of a sign-in.
	before func()
}

func (r *fakeRepo) find(app, user string) *access.Member {
	for i, m := range r.members {
		if m.WardAppID == app && m.WardUserID == user {
			return &r.members[i]
		}
	}
	return nil
}

func (r *fakeRepo) WardMember(_ context.Context, app, user string) (access.Member, error) {
	if err := r.failNext; err != nil {
		r.failNext = nil
		return access.Member{}, err
	}
	if slices.Contains(r.deleted, app+"/"+user) {
		return access.Member{}, access.ErrDeleted
	}
	if m := r.find(app, user); m != nil {
		return *m, nil
	}
	return access.Member{}, domain.ErrNotFound
}

func (r *fakeRepo) CreateWardMember(ctx context.Context, m access.Member) (access.Member, bool, error) {
	if made, err := r.WardMember(ctx, m.WardAppID, m.WardUserID); !errors.Is(err, domain.ErrNotFound) {
		return made, false, err
	}
	for _, o := range r.members {
		if strings.EqualFold(o.Name, m.Name) {
			return m, false, domain.ErrConflict
		}
	}
	m.ID = uuid.NewV7()
	r.members = append(r.members, m)
	return m, true, nil
}

func (r *fakeRepo) SetSignIn(_ context.Context, id uuid.UUID, role access.Role, email, owner string) error {
	if f := r.before; f != nil {
		r.before = nil
		f()
	}
	for i, m := range r.members {
		if m.ID == id && !m.Disabled {
			r.members[i].Role, r.members[i].Email, r.members[i].WardOwnerID = role, email, owner
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeRepo) SetWardEmail(_ context.Context, app, user, email string) error {
	if err := r.failNext; err != nil {
		r.failNext = nil
		return err
	}
	if m := r.find(app, user); m != nil && !m.Disabled {
		m.Email = email
	}
	return nil
}

func (r *fakeRepo) DemoteWardUser(_ context.Context, app, user string) error {
	if err := r.failNext; err != nil {
		r.failNext = nil
		return err
	}
	if m := r.find(app, user); m != nil {
		m.Role = access.RoleMember
	}
	return nil
}

func (r *fakeRepo) EndWardApp(_ context.Context, app string, deleted bool, _ func(uuid.UUID, string) audit.Entry) ([]string, error) {
	if deleted {
		r.deleted = append(r.deleted, app+"/")
	}
	return nil, nil
}

func (r *fakeRepo) WardUsers(_ context.Context, app string) ([]string, error) {
	var out []string
	for _, m := range r.members {
		if m.WardAppID == app && !m.Disabled {
			out = append(out, m.WardUserID)
		}
	}
	return out, nil
}

func (r *fakeRepo) WardMachines(_ context.Context, app, owner string) ([]string, error) {
	var out []string
	for _, m := range r.members {
		if m.WardAppID == app && m.WardOwnerID == owner && !m.Disabled {
			out = append(out, m.WardUserID)
		}
	}
	return out, nil
}

func (r *fakeRepo) WardAdminsAndMachines(_ context.Context, app string) ([]access.Member, error) {
	var out []access.Member
	for _, m := range r.members {
		if m.WardAppID == app && !m.Disabled && (m.Role == access.RoleAdmin || strings.HasPrefix(m.WardUserID, access.MachinePrefix)) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *fakeRepo) SetWardOwner(_ context.Context, id uuid.UUID, owner string) error {
	for i := range r.members {
		if r.members[i].ID == id {
			r.members[i].WardOwnerID = owner
		}
	}
	return nil
}

func (r *fakeRepo) EndWardUser(_ context.Context, app, user string, deleted bool, entry func(access.Member) audit.Entry) (access.Member, []string, error) {
	if deleted {
		r.deleted = append(r.deleted, app+"/"+user)
	}
	m := r.find(app, user)
	if m == nil || m.Disabled && len(r.keys[m.ID]) == 0 {
		return access.Member{}, nil, nil
	}
	m.Disabled = true
	r.audits = append(r.audits, entry(*m))
	k := r.keys[m.ID]
	delete(r.keys, m.ID)
	return *m, k, nil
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

// What is written while a user signs in or an event is handled is not undone,
// and a user that ward deleted comes back by nothing that ward or their token
// says.
func TestDeletedStaysDeleted(t *testing.T) {
	ctx := t.Context()
	repo := &fakeRepo{keys: map[uuid.UUID][]string{}}
	s := &Service{Repository: repo, Apps: []string{"app"}, AdminRoles: []string{"weir.admin"}}
	gone := access.ExternalUser{AppID: "app", UserID: "cy", Deleted: true}
	if _, err := s.SignIn(ctx, identity("cy")); err != nil {
		t.Fatal(err)
	}
	repo.before = func() {
		if err := s.UserChanged(ctx, gone); err != nil {
			t.Error(err)
		}
	}
	if m, err := s.SignIn(ctx, identity("cy", "weir.admin")); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "deleted") {
		t.Errorf("deleted during a sign-in: %+v, %v", m, err)
	}
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy", Email: "late@example.com"}); err != nil {
		t.Error(err)
	}
	if m := repo.members[0]; !m.Disabled || m.Email == "late@example.com" || m.Role != access.RoleMember {
		t.Errorf("after a late event: %+v", m)
	}
	// Turned off while signing in, and deleted before the first call.
	if _, err := s.SignIn(ctx, identity("di")); err != nil {
		t.Fatal(err)
	}
	repo.before = func() { repo.members[1].Disabled = true }
	if _, err := s.SignIn(ctx, identity("di", "weir.admin")); !errors.Is(err, ErrForbidden) {
		t.Errorf("disabled during a sign-in: %v", err)
	}
	for _, app := range []string{"app", "another"} {
		if err := s.UserChanged(ctx, access.ExternalUser{AppID: app, UserID: "ed", Deleted: true}); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.SignIn(ctx, identity("ed")); !errors.Is(err, ErrForbidden) || len(repo.members) != 2 {
		t.Errorf("a deleted user without a member: %v, %d members", err, len(repo.members))
	}
	if !slices.Equal(repo.deleted, []string{"app/cy", "app/ed"}) {
		t.Errorf("remembered %v", repo.deleted)
	}
	s.UsageRoles, s.Tokens = []string{"reads"}, tokenOf(identity("ed", "reads"))
	if _, err := s.Authenticate(ctx, "token"); !errors.Is(err, ErrForbidden) {
		t.Errorf("a deleted reader of usage: %v", err)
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
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "cy", Email: "x@example.com"}); err == nil {
		t.Fatal("db error swallowed")
	}
}

// Who has the role of an admin no more is none, also when ward still lets them
// in or refuses them for want of any role.
func TestFormerAdmin(t *testing.T) {
	const reads, admin, user = "weir.usage.read", "weir.admin", "weir.user"
	for name, tt := range map[string]struct {
		roles   []string
		refused bool
	}{
		"a member":          {[]string{user}, false},
		"a reader of usage": {[]string{reads}, false},
		"no role":           {nil, true},
	} {
		repo := &fakeRepo{}
		s := &Service{Repository: repo, Tokens: tokenOf(identity("eve", admin)), AdminRoles: []string{admin}, MemberRoles: []string{user}, UsageRoles: []string{reads}}
		if p, err := s.Authenticate(t.Context(), "token"); err != nil || !p.IsAdmin() {
			t.Fatalf("%s: %+v %v", name, p, err)
		}
		s.Tokens = tokenOf(identity("eve", tt.roles...))
		if _, err := s.Authenticate(t.Context(), "token"); errors.Is(err, ErrForbidden) != tt.refused || repo.members[0].Role != access.RoleMember {
			t.Errorf("%s: %v, %+v", name, err, repo.members[0])
		}
	}
}

// standings is a ward that says nothing of those whom it does not name.
type standings struct {
	// wrong is an app whose key is another's.
	wrong string
	says  map[string]access.WardStanding
	asked int
}

func (d *standings) ConfirmKey(_ context.Context, app string) error {
	if app == d.wrong {
		return errors.New("not this app's key")
	}
	return nil
}

func (d *standings) Standing(_ context.Context, app, user string) (access.WardStanding, error) {
	d.asked++
	if st, ok := d.says[app+"/"+user]; ok {
		return st, nil
	}
	return access.WardStanding{}, errors.New("ward is away")
}

func TestCheck(t *testing.T) {
	ctx := t.Context()
	repo := &fakeRepo{keys: map[uuid.UUID][]string{}}
	var revoked []string
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}, Logger: slog.New(slog.DiscardHandler),
		KeysRevoked: func(_ context.Context, ids []string) { revoked = append(revoked, ids...) }}
	for _, user := range []string{"still", "former", "gone", "off", "silent", "machine_on", "machine_off"} {
		m, err := s.SignIn(ctx, identity(user, "weir.admin"))
		if err != nil {
			t.Fatal(err)
		}
		repo.keys[m.ID] = []string{"key of " + user}
	}
	if _, err := s.SignIn(ctx, identity("plain")); err != nil {
		t.Fatal(err)
	}
	d := &standings{says: map[string]access.WardStanding{
		"app/still":       {State: access.WardActive, Roles: []string{"weir.admin"}},
		"app/former":      {State: access.WardActive, Roles: []string{"other"}},
		"app/gone":        {},
		"app/off":         {State: access.WardDisabled},
		"app/machine_on":  {State: access.WardActive, Roles: []string{"weir.admin"}, OwnerID: "still"},
		"app/machine_off": {State: access.WardDisabled},
	}}
	if err := s.Check(ctx, d, []string{"app"}); err == nil || !strings.Contains(err.Error(), `"silent"`) || d.asked != 7 {
		t.Errorf("check: %v, asked %d times", err, d.asked)
	}
	for user, want := range map[string]struct {
		admin, on bool
		owner     string
	}{
		"still": {true, true, ""}, "former": {false, true, ""}, "gone": {false, true, ""}, "off": {true, false, ""}, "silent": {true, true, ""},
		"machine_on": {true, true, "still"}, "machine_off": {true, false, ""}, "plain": {false, true, ""},
	} {
		if m := repo.find("app", user); (m.Role == access.RoleAdmin) != want.admin || m.Disabled == want.on || m.WardOwnerID != want.owner {
			t.Errorf("%s: %+v", user, m)
		}
	}
	if slices.Sort(revoked); !slices.Equal(revoked, []string{"key of machine_off", "key of off"}) {
		t.Errorf("revoked %v", revoked)
	}

	// The machine ends with its owner, whom ward tells of alone.
	revoked = nil
	if err := s.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "still", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if m := repo.find("app", "machine_on"); !m.Disabled || !slices.Equal(revoked, []string{"key of still", "key of machine_on"}) {
		t.Errorf("the owner's machine: %+v, revoked %v", m, revoked)
	}
}

// With the key of another app ward would answer with the roles there: nobody is
// asked about, and nobody changes.
func TestCheckNeedsTheAppsKey(t *testing.T) {
	repo := &fakeRepo{}
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}}
	other := identity("ann", "weir.admin")
	other.AppID = "other"
	for _, id := range []access.Identity{identity("eve", "weir.admin"), other} {
		if _, err := s.SignIn(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	d := &standings{wrong: "app", says: map[string]access.WardStanding{
		"app/eve": {State: access.WardActive}, "other/ann": {State: access.WardActive},
	}}
	if err := s.Check(t.Context(), d, []string{"app", "other", "empty"}); err == nil || !strings.Contains(err.Error(), `"app"`) || d.asked != 1 {
		t.Errorf("%v, asked %d times", err, d.asked)
	}
	if m := repo.find("app", "eve"); m.Role != access.RoleAdmin {
		t.Errorf("the app of the wrong key: %+v", m)
	}
	if m := repo.find("other", "ann"); m.Role == access.RoleAdmin {
		t.Errorf("the other app: %+v", m)
	}
}

// A ward that is away is not asked about every member.
func TestCheckGivesUp(t *testing.T) {
	repo := &fakeRepo{}
	s := &Service{Repository: repo, AdminRoles: []string{"weir.admin"}}
	for i := range 3 * maxSilent {
		if _, err := s.SignIn(t.Context(), identity(string(rune('a'+i)), "weir.admin")); err != nil {
			t.Fatal(err)
		}
	}
	d := &standings{}
	if err := s.Check(t.Context(), d, []string{"app"}); err == nil || d.asked != maxSilent {
		t.Errorf("%v, asked %d times", err, d.asked)
	}
}

// The owner of a machine comes with its token, for one that is a member already
// too.
func TestMachineOwner(t *testing.T) {
	repo := &fakeRepo{}
	s := &Service{Repository: repo}
	id := identity("machine_1")
	for _, owner := range []string{"", "ann"} {
		id.OwnerID = owner
		if m, err := s.SignIn(t.Context(), id); err != nil || m.WardOwnerID != owner || repo.members[0].WardOwnerID != owner {
			t.Errorf("owner %q: %+v %v", owner, m, err)
		}
	}
	// Its owner need not be a member.
	if err := s.UserChanged(t.Context(), access.ExternalUser{AppID: "app", UserID: "ann", Deleted: true}); err != nil || !repo.members[0].Disabled {
		t.Errorf("%+v %v", repo.members[0], err)
	}
}
