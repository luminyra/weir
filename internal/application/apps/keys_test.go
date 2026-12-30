package apps

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// keyStore keeps keys, members and projects in memory.
type keyStore struct {
	keys     map[string]access.Key
	members  []access.Member
	projects []access.Project
	forgot   []string
	listed   [2]*uuid.UUID
	revision int64
	fail     error // when set, Member fails with it
}

func (s *keyStore) Application(_ context.Context, ref string) (app.Application, error) {
	if ref == "foreign" {
		return app.Application{ID: uuid.NewV7(), Name: "other"}, nil
	}
	if ref == "default" || ref == app.DefaultID.String() {
		return app.Application{ID: app.DefaultID, Name: "default"}, nil
	}
	return app.Application{}, domain.ErrNotFound
}

func (s *keyStore) Member(_ context.Context, ref string) (access.Member, error) {
	if s.fail != nil {
		return access.Member{}, s.fail
	}
	for _, m := range s.members {
		if m.Name == ref || m.ID.String() == ref {
			return m, nil
		}
	}
	return access.Member{}, domain.ErrNotFound
}

func (s *keyStore) Project(_ context.Context, ref string) (access.Project, error) {
	for _, p := range s.projects {
		if p.Name == ref || p.ID.String() == ref {
			return p, nil
		}
	}
	return access.Project{}, domain.ErrNotFound
}

func (s *keyStore) ProjectByWard(_ context.Context, org string) (access.Project, error) {
	for _, p := range s.projects {
		if p.WardOrganizationID == org {
			return p, nil
		}
	}
	return access.Project{}, domain.ErrNotFound
}

func (s *keyStore) Key(_ context.Context, id string) (access.Key, error) {
	if k, ok := s.keys[id]; ok {
		return k, nil
	}
	return access.Key{}, domain.ErrNotFound
}

func (s *keyStore) ApplicationKeys(_ context.Context, member, application *uuid.UUID, _ page.Query) (page.Page[access.Key], error) {
	s.listed = [2]*uuid.UUID{member, application}
	var out page.Page[access.Key]
	for _, k := range s.keys {
		if member == nil || k.MemberID == *member {
			out.Items = append(out.Items, k)
		}
	}
	return out, nil
}

func (s *keyStore) WriteKey(ctx context.Context, action, id string, apply func(context.Context, *access.Key) error) (access.Key, int64, error) {
	var k access.Key
	if action != "create" {
		var err error
		if k, err = s.Key(ctx, id); err != nil {
			return k, 0, err
		}
	}
	if apply != nil {
		if err := apply(ctx, &k); err != nil {
			return k, 0, err
		}
	}
	if action == "delete" {
		delete(s.keys, id)
	} else {
		s.keys[k.ID] = k
	}
	s.revision++
	return k, s.revision, nil
}

func (s *keyStore) ForgetKey(id string) { s.forgot = append(s.forgot, id) }

// adm is an admin acting with no key.
var adm = access.Actor{Admin: true}

type keyRepo struct{ *keyStore }

func (r keyRepo) Member(ctx context.Context, id uuid.UUID) (access.Member, error) {
	return r.keyStore.Member(ctx, id.String())
}

func TestKeys(t *testing.T) {
	ctx := t.Context()
	admin := access.Member{ID: uuid.NewV7(), Name: "root", Role: access.RoleAdmin}
	alice := access.Member{ID: uuid.NewV7(), Name: "alice", Role: access.RoleMember}
	search := access.Project{ID: uuid.NewV7(), Name: "search"}
	s := &keyStore{keys: map[string]access.Key{}, members: []access.Member{admin, alice}, projects: []access.Project{search}}
	keys := &Keys{Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir", Changes: &changes.Service{Store: &audits{}}}

	if _, _, err := keys.Issue(ctx, adm, Issue{}); err == nil || err.Error() != "member is required" {
		t.Errorf("no member %v", err)
	}
	if _, _, err := keys.Issue(ctx, adm, Issue{Member: "bob"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unknown member %v", err)
	}
	// A failing lookup is not the caller's mistake.
	down := errors.New("database down")
	s.fail = down
	if _, _, err := keys.Issue(ctx, adm, Issue{Member: "alice"}); !errors.Is(err, down) || errors.Is(err, domain.ErrInvalid) {
		t.Errorf("failed member lookup %v", err)
	}
	s.fail = nil
	if _, _, err := keys.Issue(ctx, adm, Issue{Member: "alice", Project: "nope"}); err == nil || !strings.Contains(err.Error(), "names no project") {
		t.Errorf("unknown project %v", err)
	}
	if _, _, err := keys.Issue(ctx, adm, Issue{Member: "alice", Admin: true}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("admin key of a member %v", err)
	}
	raw, k, err := keys.Issue(ctx, adm, Issue{Member: "alice", Project: "search", Name: "laptop", Allowed: []string{}})
	if err != nil || !strings.HasPrefix(raw, "weir_") || k.MemberID != alice.ID || *k.ProjectID != search.ID || !k.DenyAll || k.ApplicationID != app.DefaultID {
		t.Fatalf("issue %+v %v", k, err)
	}
	if got, err := keys.Get(ctx, k.ID); err != nil || got.Name != "laptop" {
		t.Errorf("get %+v %v", got, err)
	}

	now := time.Now()
	none, expiry := "", now.Add(time.Hour)
	revoked, rpm := true, 5
	k, err = keys.Update(ctx, adm, k.ID, Patch{Project: &none, Inherit: true, RPM: &rpm, ExpiresAt: &expiry, SetExpiry: true, Revoked: &revoked}, now)
	if err != nil || k.ProjectID != nil || k.DenyAll || k.RPM != 5 || k.RevokedAt == nil || !k.ExpiresAt.Equal(expiry) {
		t.Fatalf("update %+v %v", k, err)
	}
	if _, err := keys.Update(ctx, adm, k.ID, Patch{Inherit: true, Allowed: &[]string{"a"}}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("inherit and allowed %v", err)
	}
	other := "nope"
	if _, err := keys.Update(ctx, adm, k.ID, Patch{Project: &other}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unknown project %v", err)
	}
	if _, err := keys.Update(ctx, access.Actor{Key: k.ID, Admin: true}, k.ID, Patch{}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("revoked own key %v", err)
	}

	root, def, nobody := "root", "", "nobody"
	if moved, err := keys.Update(ctx, adm, k.ID, Patch{Member: &root, Application: &def}, now); err != nil || moved.MemberID != admin.ID || moved.ApplicationID != app.DefaultID {
		t.Errorf("move %+v %v", moved, err)
	}
	if _, err := keys.Update(ctx, adm, k.ID, Patch{Member: &nobody}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("move to unknown member %v", err)
	}
	back := "alice"
	if _, err := keys.Update(ctx, adm, k.ID, Patch{Member: &back}, now); err != nil {
		t.Fatalf("move back %v", err)
	}

	if list, err := keys.List(ctx, "alice", "default", page.Query{}); err != nil || len(list.Items) != 1 || *s.listed[0] != alice.ID || *s.listed[1] != app.DefaultID {
		t.Errorf("list %+v %v", list, err)
	}
	if _, err := keys.List(ctx, "bob", "", page.Query{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown member %v", err)
	}
	if _, err := keys.List(ctx, "", "other", page.Query{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown application %v", err)
	}
	if list, err := keys.Own(ctx, admin.ID, app.DefaultID, page.Query{}); err != nil || len(list.Items) != 0 {
		t.Errorf("own %+v %v", list, err)
	}

	if err := keys.Delete(ctx, access.Actor{Key: k.ID, Admin: true}, k.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("delete own key %v", err)
	}
	if err := keys.Delete(ctx, adm, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete missing %v", err)
	}
	if err := keys.Delete(ctx, adm, k.ID); err != nil || len(s.keys) != 0 {
		t.Errorf("delete %v", err)
	}
	// issue, update, the two moves and delete each drop the cached key.
	if len(s.forgot) != 5 {
		t.Errorf("forgot %v", s.forgot)
	}
}

func TestOwnKeys(t *testing.T) {
	ctx := t.Context()
	admin := access.Member{ID: uuid.NewV7(), Name: "root", Role: access.RoleAdmin, WardAppID: "tools", WardUserID: "u-root"}
	ann := access.Member{ID: uuid.NewV7(), Name: "ann", Role: access.RoleMember, WardAppID: "tools", WardUserID: "u-ann"}
	local := access.Member{ID: uuid.NewV7(), Name: "local", Role: access.RoleMember}
	acme := access.Project{ID: uuid.NewV7(), Name: "acme", WardOrganizationID: "org-acme"}
	other := access.Project{ID: uuid.NewV7(), Name: "other"}
	s := &keyStore{keys: map[string]access.Key{}, members: []access.Member{admin, ann, local}, projects: []access.Project{acme, other}}
	keys := &Keys{Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir", Ward: true, Changes: &changes.Service{Store: &audits{}}}

	// weir pays for what the keys use, so members make none unless their app
	// is named.
	for _, list := range [][]string{nil, {""}, {"customers"}} {
		keys.SelfServiceApps = list
		for _, m := range []access.Member{ann, local} {
			if _, _, err := keys.IssueOwn(ctx, access.Actor{Member: m.ID}, m, "", Issue{Name: "laptop"}); !errors.Is(err, ErrNoSelfService) || len(s.keys) != 0 {
				t.Errorf("self service of %q for %s: %v", list, m.Name, err)
			}
		}
	}
	keys.SelfServiceApps = []string{"tools"}
	if _, _, err := keys.Issue(ctx, adm, Issue{Member: "local"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("key of a local member in ward mode: %v", err)
	}
	for _, in := range []Issue{{Application: "foreign"}, {RPM: 1000000}} {
		if _, _, err := keys.IssueOwn(ctx, access.Actor{}, ann, "", in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("accepted %+v: %v", in, err)
		}
	}
	_, k, err := keys.IssueOwn(ctx, access.Actor{Member: ann.ID}, ann, "org-acme", Issue{Name: "laptop", Admin: true})
	if err != nil || k.Admin || k.MemberID != ann.ID || k.ProjectID == nil || *k.ProjectID != acme.ID {
		t.Fatalf("own key %+v %v", k, err)
	}
	if _, _, err := keys.IssueOwn(ctx, access.Actor{Member: ann.ID}, ann, "org-acme", Issue{Project: "other"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("another project: %v", err)
	}
	if _, _, err := keys.IssueOwn(ctx, access.Actor{Member: ann.ID}, ann, "", Issue{Project: "acme"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("project without the organization: %v", err)
	}
	if _, k2, err := keys.IssueOwn(ctx, access.Actor{Member: admin.ID}, admin, "", Issue{Project: "other"}); err != nil || *k2.ProjectID != other.ID {
		t.Errorf("admin's project: %+v %v", k2, err)
	}
	if _, k3, err := keys.IssueOwn(ctx, access.Actor{Member: ann.ID}, ann, "org-none", Issue{}); err != nil || k3.ProjectID != nil {
		t.Errorf("unlinked organization: %+v %v", k3, err)
	}
	if list, err := keys.Mine(ctx, ann.ID, page.Query{}); err != nil || len(list.Items) != 2 || s.listed[1] != nil {
		t.Errorf("mine %+v %v", list, err)
	}
	if _, err := keys.RevokeOwn(ctx, access.Actor{Member: admin.ID}, admin.ID, k.ID, time.Now()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("revoked another's key: %v", err)
	}
	if _, err := keys.RevokeOwn(ctx, access.Actor{Member: ann.ID}, ann.ID, "missing", time.Now()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("revoked a missing key: %v", err)
	}
	if r, err := keys.RevokeOwn(ctx, access.Actor{Member: ann.ID}, ann.ID, k.ID, time.Now()); err != nil || r.RevokedAt == nil {
		t.Errorf("revoke own %+v %v", r, err)
	}
}

func TestKeyDisabledAndMoves(t *testing.T) {
	ctx := t.Context()
	admin := access.Member{ID: uuid.NewV7(), Name: "root", Role: access.RoleAdmin}
	other := access.Member{ID: uuid.NewV7(), Name: "ops", Role: access.RoleAdmin}
	s := &keyStore{keys: map[string]access.Key{}, members: []access.Member{admin, other}}
	keys := &Keys{Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir", Changes: &changes.Service{Store: &audits{}}}
	now := time.Now()

	// An unknown application is invalid input, not a missing key.
	nowhere := "nowhere"
	if _, _, err := keys.Issue(ctx, adm, Issue{Member: "root", Application: nowhere}); !errors.Is(err, domain.ErrInvalid) || err.Error() != "application: names no application" {
		t.Errorf("issue in unknown application %v", err)
	}
	_, own, err := keys.Issue(ctx, adm, Issue{Member: "root", Admin: true, Allowed: []string{"gpt-*"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Update(ctx, adm, own.ID, Patch{Application: &nowhere}, now); !errors.Is(err, domain.ErrInvalid) || errors.Is(err, domain.ErrNotFound) {
		t.Errorf("move to unknown application %v", err)
	}
	_, k, err := keys.Issue(ctx, adm, Issue{Member: "root", Disabled: true})
	if err != nil || !k.Disabled || k.Usable(now) {
		t.Fatalf("issue disabled %+v %v", k, err)
	}

	// The caller's own key cannot be disabled nor moved to another member.
	me := access.Actor{Member: admin.ID, Key: own.ID, Admin: true}
	on, off, ops := true, false, "ops"
	if _, err := keys.Update(ctx, me, own.ID, Patch{Disabled: &on}, now); err == nil || err.Error() != "key: cannot disable the current key" {
		t.Errorf("disable own key %v", err)
	}
	if _, err := keys.Update(ctx, me, own.ID, Patch{Member: &ops}, now); err == nil || err.Error() != "key: cannot move the current key to another member" {
		t.Errorf("move own key %v", err)
	}
	// Another key is disabled and enabled again, keeping its allowed list.
	got, err := keys.Update(ctx, me, k.ID, Patch{Disabled: &off}, now)
	if err != nil || got.Disabled || !got.Usable(now) {
		t.Errorf("enable %+v %v", got, err)
	}
	got, err = keys.Update(ctx, me, own.ID, Patch{Name: &ops}, now)
	if err != nil || got.Disabled || len(got.Allowed) != 1 {
		t.Errorf("rename own %+v %v", got, err)
	}
	if got, err := keys.Update(ctx, adm, own.ID, Patch{Disabled: &on}, now); err != nil || !got.Disabled || got.Allowed[0] != "gpt-*" {
		t.Errorf("disable %+v %v", got, err)
	}
}

func TestKeyCommands(t *testing.T) {
	ctx := t.Context()
	root := access.Member{ID: uuid.NewV7(), Name: "root", Role: access.RoleAdmin}
	alice := access.Member{ID: uuid.NewV7(), Name: "alice", Role: access.RoleMember, WardAppID: "tools"}
	s := &keyStore{keys: map[string]access.Key{}, members: []access.Member{root, alice}}
	log := &audits{}
	keys := &Keys{SelfServiceApps: []string{"tools"}, Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir", DefaultRPM: 60, Changes: &changes.Service{Store: log}}
	member := access.Actor{Member: alice.ID, Key: "own"}
	now := time.Now()

	// Members may not use the admin commands, which open no transaction.
	if _, _, err := keys.Issue(ctx, member, Issue{Member: "alice"}); !errors.Is(err, writ.ErrForbidden) {
		t.Errorf("issue %v", err)
	}
	if _, err := keys.Update(ctx, member, "k", Patch{}, now); !errors.Is(err, writ.ErrForbidden) {
		t.Errorf("update %v", err)
	}
	if err := keys.Delete(ctx, member, "k"); !errors.Is(err, writ.ErrForbidden) || log.txs != 0 {
		t.Errorf("delete %v, txs %d", err, log.txs)
	}
	// They issue and revoke their own.
	_, k, err := keys.IssueOwn(ctx, member, alice, "", Issue{Name: "laptop"})
	if err != nil || len(log.entries) != 1 || log.entries[0].Action != "create" || log.entries[0].Detail["revision"] != int64(1) {
		t.Fatalf("own key %+v %v, audit %+v", k, err, log.entries)
	}
	if _, err := keys.RevokeOwn(ctx, member, alice.ID, k.ID, now); err != nil || len(log.entries) != 2 || log.entries[1].Detail["revoked"] != true {
		t.Fatalf("revoke own %v, audit %+v", err, log.entries)
	}

	// A move is audited with where the key was.
	admin := access.Actor{Member: root.ID, Admin: true}
	to := "root"
	if _, err := keys.Update(ctx, admin, k.ID, Patch{Member: &to}, now); err != nil {
		t.Fatal(err)
	}
	moved := log.entries[2].Detail
	if moved["previous_member_id"] != alice.ID || moved["member_id"] != root.ID || moved["previous_application_id"] != nil {
		t.Errorf("move audit %+v", moved)
	}
	// A failed audit entry fails the change, and the cache keeps the key.
	log.fail = errors.New("down")
	forgot, kept := len(s.forgot), s.keys[k.ID]
	if err := keys.Delete(ctx, admin, k.ID); err != log.fail || len(s.forgot) != forgot {
		t.Errorf("audit failure %v, forgot %v", err, s.forgot)
	}
	log.fail = nil
	s.keys[k.ID] = kept // the database rolls the delete back
	if err := keys.Delete(ctx, admin, k.ID); err != nil || log.entries[3].Action != "delete" || log.entries[3].Detail["member_id"] != root.ID {
		t.Errorf("delete %v, audit %+v", err, log.entries)
	}
	if log.notified != 4 {
		t.Errorf("notified %d", log.notified)
	}
}

// Only an admin makes a key an application's own.
func TestApplicationsOwnKeys(t *testing.T) {
	ctx := t.Context()
	alice := access.Member{ID: uuid.NewV7(), Name: "alice", Role: access.RoleMember, WardAppID: "tools"}
	s := &keyStore{keys: map[string]access.Key{}, members: []access.Member{alice}}
	keys := &Keys{Repository: keyRepo{s}, Directory: s, Prefix: "weir", SelfServiceApps: []string{"tools"}, Changes: &changes.Service{Store: &audits{}}}
	_, k, err := keys.Issue(ctx, adm, Issue{Member: "alice", EndUsers: true})
	if err != nil || !k.EndUsers {
		t.Fatalf("issued %+v %v", k, err)
	}
	off := false
	if k, err = keys.Update(ctx, adm, k.ID, Patch{EndUsers: &off}, time.Now()); err != nil || k.EndUsers {
		t.Errorf("updated %+v %v", k, err)
	}
	if _, k, err := keys.IssueOwn(ctx, access.Actor{Member: alice.ID}, alice, "", Issue{EndUsers: true}); err != nil || k.EndUsers {
		t.Errorf("a member's own %+v %v", k, err)
	}
}
