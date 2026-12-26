//go:build integration

package persistence_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// ward deletes a user, or a machine, while everything else that writes their
// member goes on, many times over: they end turned off, every key revoked, and
// nothing brings them back.
func TestWardDeletionWins(t *testing.T) {
	db, st := dbtest.Store(t)
	id := &identity.Service{Repository: st, Apps: []string{"app"}, AdminRoles: []string{"weir.admin"}, Logger: slog.New(slog.DiscardHandler)}
	admins := &members.Service{Repo: st, Changes: &changes.Service{Store: st}, Ward: true}
	by := access.Actor{Admin: true}
	const rounds = 60
	for round := range rounds {
		user := fmt.Sprintf("u-%d", round)
		if round%2 == 1 {
			user = fmt.Sprintf("machine_%d", round)
		}
		ctx := t.Context()
		as := func(email string, roles ...string) access.Identity {
			return access.Identity{AppID: "app", UserID: user, Name: user, Email: email, Roles: roles}
		}
		var m access.Member
		// Every third is deleted at their first call.
		if round%3 != 0 {
			var err error
			if m, err = id.SignIn(ctx, as("first@example.com")); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateKey(ctx, newKey(m)); err != nil {
				t.Fatal(err)
			}
		}
		allowed := func(err error) bool {
			return err == nil || errors.Is(err, identity.ErrForbidden) || errors.Is(err, domain.ErrInvalid) || errors.Is(err, domain.ErrNotFound)
		}
		work := []func(context.Context) error{
			func(ctx context.Context) error {
				return id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: user, Deleted: true})
			},
			func(ctx context.Context) error {
				return id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: user, Email: "created@example.com"})
			},
			func(ctx context.Context) error {
				return id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: user, Email: "updated@example.com"})
			},
			func(ctx context.Context) error {
				_, err := id.SignIn(ctx, as("signed@example.com", "weir.admin"))
				return err
			},
			func(ctx context.Context) error {
				m, err := id.SignIn(ctx, as("key@example.com"))
				if err != nil {
					return err
				}
				return st.CreateKey(ctx, newKey(m))
			},
			func(ctx context.Context) error {
				_, err := admins.UpdateMember(ctx, by, user, func(m *access.Member) error { m.MaxConcurrency = 7; return nil })
				return err
			},
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, f := range work {
			wg.Go(func() {
				<-start
				if err := f(ctx); !allowed(err) {
					t.Errorf("round %d, %d: %v", round, i, err)
				}
			})
		}
		close(start)
		wg.Wait()

		// Late, repeated, and with the token from before.
		for _, f := range work[1:] {
			if err := f(ctx); !allowed(err) {
				t.Errorf("round %d, late: %v", round, err)
			}
		}
		if _, err := id.SignIn(ctx, as("back@example.com")); !errors.Is(err, identity.ErrForbidden) {
			t.Errorf("round %d: signs in again: %v", round, err)
		}
		type state struct {
			On     int `db:"on"`
			Usable int `db:"usable"`
		}
		got, err := db.Get[state](ctx, `SELECT (SELECT count(*) FROM members WHERE ward_user_id = @u AND NOT disabled) AS on,
			(SELECT count(*) FROM keys k JOIN members m ON m.id = k.member_id WHERE m.ward_user_id = @u AND k.revoked_at IS NULL) AS usable`, cask.Args{"u": user})
		if err != nil || got != (state{}) {
			t.Fatalf("round %d, %s: %d members on, %d keys not revoked, %v", round, user, got.On, got.Usable, err)
		}
	}
}

func newKey(m access.Member) *access.Key {
	k := &access.Key{ID: rand.Text(), MemberID: m.ID}
	_, _ = rand.Read(k.Hash[:])
	return k
}

// Each write that used to write the whole member is held between its read and
// its write, with ward's deletion in between.
func TestStaleMemberIsNotWrittenBack(t *testing.T) {
	_, st := dbtest.Store(t)
	ctx := t.Context()
	id := &identity.Service{Repository: st, AdminRoles: []string{"weir.admin"}, Logger: slog.New(slog.DiscardHandler)}
	m, err := id.SignIn(ctx, access.Identity{AppID: "app", UserID: "u", Name: "u", Email: "a@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	k := newKey(m)
	if err := st.CreateKey(ctx, k); err != nil {
		t.Fatal(err)
	}
	if err := id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "u", Deleted: true}); err != nil {
		t.Fatal(err)
	}
	// m is as it was read before.
	if err := st.SetSignIn(ctx, m.ID, access.RoleAdmin, "b@example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("sign-in: %v", err)
	}
	if err := errors.Join(st.SetWardEmail(ctx, "app", "u", "b@example.com"), st.DemoteWardUser(ctx, "app", "u")); err != nil {
		t.Error(err)
	}
	if err := st.CreateKey(ctx, newKey(m)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a key of a member that is off: %v", err)
	}
	if _, _, err := st.WriteKey(ctx, "update", k.ID, func(_ context.Context, k *access.Key) error { k.RevokedAt = nil; return nil }); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a revoked key again: %v", err)
	}
	got, err := st.Member(ctx, m.ID)
	if err != nil || !got.Disabled || got.Email != "a@example.com" || got.Role != access.RoleMember {
		t.Errorf("%+v, %v", got, err)
	}

	// An admin may turn them on, and give them a key; ward's word of their
	// deletion stands against their own token.
	admins := &members.Service{Repo: st, Changes: &changes.Service{Store: st}, Ward: true}
	if got, err = admins.UpdateMember(ctx, access.Actor{Admin: true}, "u", func(m *access.Member) error { m.Disabled = false; return nil }); err != nil || got.Disabled {
		t.Fatalf("turned on: %+v, %v", got, err)
	}
	if err := st.CreateKey(ctx, newKey(m)); err != nil {
		t.Error(err)
	}
	if _, err := id.SignIn(ctx, access.Identity{AppID: "app", UserID: "u", Name: "u"}); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("their old token: %v", err)
	}
	// weir user delete finds them, and one that is off with a key left.
	for _, off := range []bool{false, true} {
		if users, err := st.WardUsers(ctx, "app"); err != nil || len(users) != 1 {
			t.Errorf("off %v: found %v, %v", off, users, err)
		}
		m.Disabled = true
		if err := st.UpdateMember(ctx, &m); err != nil {
			t.Fatal(err)
		}
	}
	if err := id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "u", Deleted: true}); err != nil {
		t.Fatal(err)
	}
	if users, err := st.WardUsers(ctx, "app"); err != nil || len(users) != 0 {
		t.Errorf("after the deletion: %v, %v", users, err)
	}
}

// Those whom ward deleted before weir kept a record of it are in the audit
// log, from which the migration takes them.
func TestDeletionsFromTheAuditLog(t *testing.T) {
	db, st := dbtest.Store(t)
	ctx := t.Context()
	id := &identity.Service{Repository: st, Logger: slog.New(slog.DiscardHandler)}
	for user, u := range map[string]access.ExternalUser{"gone": {Deleted: true}, "off": {Disabled: true}} {
		if _, err := id.SignIn(ctx, access.Identity{AppID: "app", UserID: user, Name: user}); err != nil {
			t.Fatal(err)
		}
		u.AppID, u.UserID = "app", user
		if err := id.UserChanged(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"DROP TABLE ward_deletions", "DELETE FROM cask_migrations WHERE version = 5"} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := db.List[string](ctx, "SELECT ward_app_id || '/' || ward_user_id FROM ward_deletions"); err != nil || len(got) != 1 || got[0] != "app/gone" {
		t.Errorf("%v, %v", got, err)
	}
}

// wards answers for ward whether it has a user, and does something first.
type wards func() (bool, error)

func (w wards) HasUser(context.Context, string, string) (bool, error) { return w() }

// An admin lets a user in again whom weir takes for deleted by mistake, by
// ward's word alone, and not over a deletion that ward tells of meanwhile.
func TestReadmitMember(t *testing.T) {
	db, st := dbtest.Store(t)
	ctx := t.Context()
	id := &identity.Service{Repository: st, Logger: slog.New(slog.DiscardHandler)}
	deleted := func() {
		t.Helper()
		if err := id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "u", Deleted: true}); err != nil {
			t.Fatal(err)
		}
	}
	token := access.Identity{AppID: "app", UserID: "u", Name: "u"}
	m, err := id.SignIn(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	k := newKey(m)
	if err := st.CreateKey(ctx, k); err != nil {
		t.Fatal(err)
	}
	admins := &members.Service{Repo: st, Changes: &changes.Service{Store: st}, Ward: true}
	by := access.Actor{Admin: true, Name: "boss"}
	there := wards(func() (bool, error) { return true, nil })
	refused := func(what string, w members.Wards, want error) {
		t.Helper()
		admins.Wards = w
		if _, err := admins.ReadmitMember(ctx, by, "u"); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
		if _, err := id.SignIn(ctx, token); !errors.Is(err, identity.ErrForbidden) && what != "not deleted" {
			t.Errorf("%s: signed in: %v", what, err)
		}
	}
	refused("not deleted", there, domain.ErrInvalid)
	deleted()
	if gone, err := admins.WardDeleted(ctx, m.ID); err != nil || !gone[m.ID] {
		t.Errorf("shown as deleted: %v, %v", gone, err)
	}
	refused("no address of ward", nil, domain.ErrInvalid)
	refused("ward is away", wards(func() (bool, error) { return false, errors.New("connection refused") }), members.ErrWardSilent)
	refused("ward does not have them", wards(func() (bool, error) { return false, nil }), domain.ErrInvalid)
	refused("ward deletes them meanwhile", wards(func() (bool, error) { deleted(); return true, nil }), domain.ErrInvalid)
	admins.Wards = there
	if _, err := admins.ReadmitMember(ctx, access.Actor{}, "u"); err == nil {
		t.Error("readmitted by nobody")
	}

	// Turning the member on alone forgets nothing.
	if _, err := admins.UpdateMember(ctx, by, "u", func(m *access.Member) error { m.Disabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := id.SignIn(ctx, token); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("signed in after being turned on alone: %v", err)
	}
	if got, err := admins.ReadmitMember(ctx, by, "u"); err != nil || got.Disabled {
		t.Fatalf("%+v, %v", got, err)
	}
	if got, err := id.SignIn(ctx, token); err != nil || got.ID != m.ID {
		t.Errorf("signed in as %+v, %v", got, err)
	}
	if got, err := st.Key(ctx, k.ID); err != nil || got.RevokedAt == nil {
		t.Errorf("the old key: %+v, %v", got, err)
	}
	if err := st.CreateKey(ctx, newKey(m)); err != nil {
		t.Error(err)
	}
	if n, err := db.Get[int](ctx, "SELECT count(*) FROM audit_log WHERE action = 'readmit' AND resource_id = @id AND detail->>'ward_user_id' = 'u'", cask.Args{"id": m.ID.String()}); err != nil || n != 1 {
		t.Errorf("%d entries in the audit log, %v", n, err)
	}
	if gone, err := admins.WardDeleted(ctx, m.ID); err != nil || gone[m.ID] {
		t.Errorf("still shown as deleted: %v, %v", gone, err)
	}
	// A deletion after that ends them as any other.
	deleted()
	if _, err := id.SignIn(ctx, token); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("signed in after another deletion: %v", err)
	}
}
