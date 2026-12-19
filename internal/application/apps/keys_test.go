package apps

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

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

func (s *keyStore) WriteKey(ctx context.Context, _ access.Actor, action, id string, apply func(context.Context, *access.Key) error) (access.Key, error) {
	var k access.Key
	if action != "create" {
		var err error
		if k, err = s.Key(ctx, id); err != nil {
			return k, err
		}
	}
	if apply != nil {
		if err := apply(ctx, &k); err != nil {
			return k, err
		}
	}
	if action == "delete" {
		delete(s.keys, id)
	} else {
		s.keys[k.ID] = k
	}
	return k, nil
}

func (s *keyStore) ForgetKey(id string) { s.forgot = append(s.forgot, id) }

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
	keys := Keys{Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir"}

	if _, _, err := keys.Issue(ctx, access.Actor{}, Issue{}); err == nil || err.Error() != "member is required" {
		t.Errorf("no member %v", err)
	}
	if _, _, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "bob"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unknown member %v", err)
	}
	if _, _, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "alice", Project: "nope"}); err == nil || !strings.Contains(err.Error(), "names no project") {
		t.Errorf("unknown project %v", err)
	}
	if _, _, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "alice", Admin: true}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("admin key of a member %v", err)
	}
	raw, k, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "alice", Project: "search", Name: "laptop", Allowed: []string{}})
	if err != nil || !strings.HasPrefix(raw, "weir_") || k.MemberID != alice.ID || *k.ProjectID != search.ID || !k.DenyAll || k.ApplicationID != app.DefaultID {
		t.Fatalf("issue %+v %v", k, err)
	}
	if got, err := keys.Get(ctx, k.ID); err != nil || got.Name != "laptop" {
		t.Errorf("get %+v %v", got, err)
	}

	now := time.Now()
	none, expiry := "", now.Add(time.Hour)
	revoked, rpm := true, 5
	k, err = keys.Update(ctx, access.Actor{}, k.ID, Patch{Project: &none, Inherit: true, RPM: &rpm, ExpiresAt: &expiry, SetExpiry: true, Revoked: &revoked}, now)
	if err != nil || k.ProjectID != nil || k.DenyAll || k.RPM != 5 || k.RevokedAt == nil || !k.ExpiresAt.Equal(expiry) {
		t.Fatalf("update %+v %v", k, err)
	}
	if _, err := keys.Update(ctx, access.Actor{}, k.ID, Patch{Inherit: true, Allowed: &[]string{"a"}}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("inherit and allowed %v", err)
	}
	other := "nope"
	if _, err := keys.Update(ctx, access.Actor{}, k.ID, Patch{Project: &other}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unknown project %v", err)
	}
	if _, err := keys.Update(ctx, access.Actor{Key: k.ID}, k.ID, Patch{}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("revoked own key %v", err)
	}

	root, def, nobody := "root", "", "nobody"
	if moved, err := keys.Update(ctx, access.Actor{}, k.ID, Patch{Member: &root, Application: &def}, now); err != nil || moved.MemberID != admin.ID || moved.ApplicationID != app.DefaultID {
		t.Errorf("move %+v %v", moved, err)
	}
	if _, err := keys.Update(ctx, access.Actor{}, k.ID, Patch{Member: &nobody}, now); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("move to unknown member %v", err)
	}
	back := "alice"
	if _, err := keys.Update(ctx, access.Actor{}, k.ID, Patch{Member: &back}, now); err != nil {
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

	if err := keys.Delete(ctx, access.Actor{Key: k.ID}, k.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("delete own key %v", err)
	}
	if err := keys.Delete(ctx, access.Actor{}, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete missing %v", err)
	}
	if err := keys.Delete(ctx, access.Actor{}, k.ID); err != nil || len(s.keys) != 0 {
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
	keys := Keys{Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir", Ward: true}

	if _, _, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "local"}); !errors.Is(err, domain.ErrInvalid) {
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
	keys := Keys{Repository: keyRepo{s}, Directory: s, Cache: s, Prefix: "weir"}
	now := time.Now()

	// An unknown application is invalid input, not a missing key.
	nowhere := "nowhere"
	if _, _, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "root", Application: nowhere}); !errors.Is(err, domain.ErrInvalid) || err.Error() != "application: names no application" {
		t.Errorf("issue in unknown application %v", err)
	}
	_, own, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "root", Admin: true, Allowed: []string{"gpt-*"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Update(ctx, access.Actor{}, own.ID, Patch{Application: &nowhere}, now); !errors.Is(err, domain.ErrInvalid) || errors.Is(err, domain.ErrNotFound) {
		t.Errorf("move to unknown application %v", err)
	}
	_, k, err := keys.Issue(ctx, access.Actor{}, Issue{Member: "root", Disabled: true})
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
	if got, err := keys.Update(ctx, access.Actor{}, own.ID, Patch{Disabled: &on}, now); err != nil || !got.Disabled || got.Allowed[0] != "gpt-*" {
		t.Errorf("disable %+v %v", got, err)
	}
}
