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
		if p.Name == ref {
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
	if len(s.forgot) != 3 {
		t.Errorf("forgot %v", s.forgot)
	}
}
