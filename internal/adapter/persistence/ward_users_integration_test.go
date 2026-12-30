//go:build integration

package persistence_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	mrand "math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/persistence/migrations"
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
	if err := st.SetSignIn(ctx, m.ID, access.RoleAdmin, "b@example.com", ""); !errors.Is(err, domain.ErrNotFound) {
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
	// Replay only the backfill under test. The schema already has all
	// subsequent migrations, so its migration ledger must stay intact.
	backfill, err := migrations.FS.ReadFile("0005_ward_deletions.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "DROP TABLE ward_deletions"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, string(backfill)); err != nil {
		t.Fatal(err)
	}
	if got, err := db.List[string](ctx, "SELECT ward_app_id || '/' || ward_user_id FROM ward_deletions"); err != nil || len(got) != 1 || got[0] != "app/gone" {
		t.Errorf("%v, %v", got, err)
	}
}

// wards answers for ward about a user, and does something first.
type wards func() (access.WardState, error)

func (w wards) UserState(context.Context, string, string) (access.WardState, error) { return w() }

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
	there := wards(func() (access.WardState, error) { return access.WardActive, nil })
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
	refused("ward is away", wards(func() (access.WardState, error) { return access.WardActive, errors.New("connection refused") }), members.ErrWardSilent)
	refused("ward does not have them", wards(func() (access.WardState, error) { return access.WardGone, nil }), domain.ErrInvalid)
	refused("ward has disabled them", wards(func() (access.WardState, error) { return access.WardDisabled, nil }), domain.ErrInvalid)
	refused("ward deletes them meanwhile", wards(func() (access.WardState, error) { deleted(); return access.WardActive, nil }), domain.ErrInvalid)
	// The member is off already, so that the event has nothing else to change.
	disabled := func() {
		t.Helper()
		if err := id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "u", Disabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	refused("ward disables them meanwhile", wards(func() (access.WardState, error) { disabled(); return access.WardActive, nil }), domain.ErrInvalid)
	// It is asked again then, to say which it is.
	asked := 0
	admins.Wards = wards(func() (access.WardState, error) {
		if asked++; asked > 1 {
			return access.WardDisabled, nil
		}
		disabled()
		return access.WardActive, nil
	})
	if _, err := admins.ReadmitMember(ctx, by, "u"); err == nil || !strings.Contains(err.Error(), "ward has disabled this account") || asked != 2 {
		t.Errorf("asked %d times: %v", asked, err)
	}
	if n, err := db.Get[int](ctx, "SELECT count(*) FROM members WHERE NOT disabled", cask.Args{}); err != nil || n != 0 {
		t.Errorf("%d members are on after refusals, %v", n, err)
	}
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
	// What ward tells after that ends them as any other, and all their keys.
	for _, end := range []func(){disabled, deleted} {
		if _, err := admins.UpdateMember(ctx, by, "u", func(m *access.Member) error { m.Disabled = false; return nil }); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateKey(ctx, newKey(m)); err != nil {
			t.Fatal(err)
		}
		end()
		if _, err := id.SignIn(ctx, token); !errors.Is(err, identity.ErrForbidden) {
			t.Errorf("signed in after ward ended them: %v", err)
		}
		if n, err := st.UsableKeys(ctx, m.ID); err != nil || n != 0 {
			t.Errorf("%d keys work after ward ended them, %v", n, err)
		}
	}
}

// slowWard has the users of a test. Its answers take a while to come, as those
// of the real one: what they say may be over by then.
type slowWard struct {
	mu    sync.Mutex
	state map[string]access.WardState
}

func (w *slowWard) set(user string, s access.WardState) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state[user] = s
}

func (w *slowWard) UserState(_ context.Context, _, user string) (access.WardState, error) {
	w.mu.Lock()
	s := w.state[user]
	w.mu.Unlock()
	time.Sleep(mrand.N(4 * time.Millisecond))
	return s, nil
}

// ward disables or deletes a user, or a machine, while admins let them in again
// after a deletion that was a mistake, and they sign in and make keys: they end
// turned off, with no key that works, whatever comes late or twice.
func TestWardWinsOverReadmission(t *testing.T) {
	db, st := dbtest.Store(t)
	ward := &slowWard{state: map[string]access.WardState{}}
	id := &identity.Service{Repository: st, Apps: []string{"app"}, Logger: slog.New(slog.DiscardHandler)}
	admins := &members.Service{Repo: st, Changes: &changes.Service{Store: st}, Ward: true, Wards: ward}
	by := access.Actor{Admin: true}
	const rounds = 240
	readmitted := 0
	for round := range rounds {
		ctx, user := t.Context(), fmt.Sprintf("u-%d", round)
		if round%2 == 1 {
			user = fmt.Sprintf("machine_%d", round)
		}
		ward.set(user, access.WardActive)
		token := access.Identity{AppID: "app", UserID: user, Name: user}
		tell := func(u access.ExternalUser) func() error {
			u.AppID, u.UserID = "app", user
			return func() error { return id.UserChanged(ctx, u) }
		}
		disabled, deleted := tell(access.ExternalUser{Disabled: true}), tell(access.ExternalUser{Deleted: true})
		m, err := id.SignIn(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(st.CreateKey(ctx, newKey(m)), deleted()); err != nil {
			t.Fatal(err)
		}
		// ward changes first, and tells of it after that.
		end := func(state access.WardState, event func() error) func() error {
			return func() error {
				time.Sleep(mrand.N(4 * time.Millisecond))
				ward.set(user, state)
				time.Sleep(mrand.N(2 * time.Millisecond))
				return event()
			}
		}
		readmit := func() error { _, err := admins.ReadmitMember(ctx, by, user); return err }
		signIn := func() error { _, err := id.SignIn(ctx, token); return err }
		key := func() error {
			if err := signIn(); err != nil {
				return err
			}
			return st.CreateKey(ctx, newKey(m))
		}
		update := tell(access.ExternalUser{Email: "late@example.com"})
		work := []func() error{readmit, readmit, signIn, key, key, update}
		switch round / 2 % 3 {
		case 0:
			work = append(work, end(access.WardDisabled, disabled))
		case 1:
			work = append(work, end(access.WardGone, deleted))
		case 2:
			work = append(work, func() error {
				return errors.Join(end(access.WardDisabled, disabled)(), end(access.WardGone, deleted)())
			})
		}
		allowed := func(err error) bool {
			return err == nil || errors.Is(err, identity.ErrForbidden) || errors.Is(err, domain.ErrInvalid)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, f := range work {
			wg.Go(func() {
				<-start
				if err := f(); !allowed(err) {
					t.Errorf("round %d, %d: %v", round, i, err)
				}
			})
		}
		close(start)
		wg.Wait()
		type state struct {
			On         int `db:"on"`
			Usable     int `db:"usable"`
			Readmitted int `db:"readmitted"`
		}
		ended := func(when string) state {
			got, err := db.Get[state](ctx, `SELECT (SELECT count(*) FROM members WHERE id = @id AND NOT disabled) AS on,
				(SELECT count(*) FROM keys WHERE member_id = @id AND revoked_at IS NULL) AS usable,
				(SELECT count(*) FROM audit_log WHERE action = 'readmit' AND resource_id = @id::text) AS readmitted`, cask.Args{"id": m.ID})
			if err != nil || got.On != 0 || got.Usable != 0 {
				t.Errorf("round %d, %s, %s: %+v, %v", round, user, when, got, err)
			}
			return got
		}
		// Before anything comes late, which would hide what went wrong.
		got := ended("at once")
		for i, f := range []func() error{update, readmit, key, disabled, readmit, key} {
			if err := f(); !allowed(err) || err == nil && (i == 1 || i == 2 || i > 3) {
				t.Errorf("round %d, late %d: %v", round, i, err)
			}
			ended(fmt.Sprintf("after late %d", i))
		}
		readmitted += got.Readmitted
	}
	// Else the rounds would show nothing: some are let in before ward's word.
	if readmitted == 0 || readmitted == rounds {
		t.Errorf("%d of %d rounds let somebody in", readmitted, rounds)
	}
	t.Logf("%d of %d rounds let somebody in first", readmitted, rounds)
}

// With an app that ward deleted go the applications linked to it and the members
// of its users, and no token from before makes another; those of another app stay.
func TestWardAppDeleted(t *testing.T) {
	db, st := dbtest.Store(t)
	ctx := t.Context()
	id := &identity.Service{Repository: st, Apps: []string{"app", "blog"}, Logger: slog.New(slog.DiscardHandler)}
	var forgotten []string
	id.KeysRevoked = func(_ context.Context, ids []string) { forgotten = append(forgotten, ids...) }
	for _, who := range []string{"app/ann", "app/machine_1", "blog/bob"} {
		at, user, _ := strings.Cut(who, "/")
		m, err := id.SignIn(ctx, access.Identity{AppID: at, UserID: user, Name: user})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.CreateKey(ctx, newKey(m)); err != nil {
			t.Fatal(err)
		}
	}
	for name, at := range map[string]string{"shop": "app", "news": "blog"} {
		if _, err := db.Exec(ctx, "INSERT INTO applications (id, name, ward_issuer, ward_app_id) VALUES (gen_random_uuid(), @name, 'https://ward.test', @app)", cask.Args{"name": name, "app": at}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // told again, it changes nothing.
		if err := id.AppDeleted(ctx, "app"); err != nil {
			t.Fatal(err)
		}
	}
	if len(forgotten) != 2 {
		t.Errorf("%d keys are forgotten, want 2", len(forgotten))
	}
	for what, query := range map[string]string{
		"applications": "SELECT coalesce(string_agg(name, ' ' ORDER BY name), '') FROM applications WHERE NOT disabled",
		"members":      "SELECT coalesce(string_agg(name, ' ' ORDER BY name), '') FROM members WHERE NOT disabled",
		"keys":         "SELECT coalesce(string_agg(m.name, ' ' ORDER BY m.name), '') FROM keys k JOIN members m ON m.id = k.member_id WHERE k.revoked_at IS NULL",
	} {
		want := map[string]string{"applications": "default news", "members": "bob", "keys": "bob"}[what]
		if got, err := db.Get[string](ctx, query); err != nil || got != want {
			t.Errorf("%s that are on: %q, %v; want %q", what, got, err, want)
		}
	}
	for _, user := range []string{"ann", "new"} {
		if _, err := id.SignIn(ctx, access.Identity{AppID: "app", UserID: user, Name: user}); !errors.Is(err, identity.ErrForbidden) {
			t.Errorf("%s with a token from before: %v", user, err)
		}
	}
	if _, err := id.SignIn(ctx, access.Identity{AppID: "blog", UserID: "cid", Name: "cid"}); err != nil {
		t.Errorf("a user of another app: %v", err)
	}
	if n, err := db.Get[int](ctx, "SELECT count(*) FROM audit_log WHERE action = 'disable' AND detail->>'reason' = 'ward app deleted'"); err != nil || n != 1 {
		t.Errorf("%d records of applications, %v", n, err)
	}
}

// The periodic check reads the admins and the machines of an app that still have
// access, and a machine is found by its owner.
func TestWardAdminsAndMachines(t *testing.T) {
	_, st := dbtest.Store(t)
	ctx := t.Context()
	id := &identity.Service{Repository: st, AdminRoles: []string{"weir.admin"}, Logger: slog.New(slog.DiscardHandler)}
	made := map[string]access.Member{}
	for _, x := range []access.Identity{
		{AppID: "app", UserID: "boss", Roles: []string{"weir.admin"}}, {AppID: "app", UserID: "plain"}, {AppID: "app", UserID: "machinery"},
		{AppID: "app", UserID: "machine_1", OwnerID: "plain"}, {AppID: "app", UserID: "machine_2"}, {AppID: "other", UserID: "machine_3", OwnerID: "plain"},
	} {
		x.Name = x.UserID
		m, err := id.SignIn(ctx, x)
		if err != nil {
			t.Fatal(err)
		}
		made[x.UserID] = m
	}
	reads := func(want ...string) {
		t.Helper()
		list, err := st.WardAdminsAndMachines(ctx, "app")
		var got []string
		for _, m := range list {
			got = append(got, m.WardUserID)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("admins and machines %v, want %v, %v", got, want, err)
		}
	}
	owned := func(owner string, want ...string) {
		t.Helper()
		if got, err := st.WardMachines(ctx, "app", owner); err != nil || !slices.Equal(got, want) {
			t.Errorf("machines of %q: %v, want %v, %v", owner, got, want, err)
		}
	}
	reads("boss", "machine_1", "machine_2")
	owned("plain", "machine_1")
	owned("")
	if err := st.SetWardOwner(ctx, made["machine_2"].ID, "plain"); err != nil {
		t.Fatal(err)
	}
	owned("plain", "machine_1", "machine_2")
	k := newKey(made["machine_2"])
	if err := st.CreateKey(ctx, k); err != nil {
		t.Fatal(err)
	}
	if err := id.UserChanged(ctx, access.ExternalUser{AppID: "app", UserID: "plain", Disabled: true}); err != nil {
		t.Fatal(err)
	}
	reads("boss")
	owned("plain")
	if got, err := st.Key(ctx, k.ID); err != nil || got.RevokedAt == nil {
		t.Errorf("the machine's key: %+v, %v", got, err)
	}
	if m, err := st.Member(ctx, made["machine_3"].ID); err != nil || m.Disabled || m.WardOwnerID != "plain" {
		t.Errorf("the machine of another app: %+v, %v", m, err)
	}
}
