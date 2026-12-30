package persistence

import (
	"cmp"
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
)

type memberPO struct {
	ID             uuid.UUID `db:"id,pk"`
	Name           string    `db:"name"`
	Email          string    `db:"email"`
	Avatar         string    `db:"avatar"`
	Role           string    `db:"role"`
	Disabled       bool      `db:"disabled"`
	MaxConcurrency int       `db:"max_concurrency"`
	WardAppID      string    `db:"ward_app_id"`
	WardUserID     string    `db:"ward_user_id"`
	WardOwnerID    string    `db:"ward_owner_id"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

func (po memberPO) domain() access.Member {
	return access.Member{ID: po.ID, Name: po.Name, Email: po.Email, Avatar: po.Avatar, Role: access.Role(po.Role), Disabled: po.Disabled, MaxConcurrency: po.MaxConcurrency,
		WardAppID: po.WardAppID, WardUserID: po.WardUserID, WardOwnerID: po.WardOwnerID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

func memberRow(m *access.Member) memberPO {
	return memberPO{ID: m.ID, Name: m.Name, Email: m.Email, Avatar: m.Avatar, Role: string(m.Role), Disabled: m.Disabled, MaxConcurrency: m.MaxConcurrency,
		WardAppID: m.WardAppID, WardUserID: m.WardUserID, WardOwnerID: m.WardOwnerID, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// Members lists the members by name.
func (s *Store) Members(ctx context.Context) ([]access.Member, error) {
	rows, err := s.db.List[memberPO](ctx, "SELECT * FROM members ORDER BY lower(name)")
	return mapRows(rows, memberPO.domain), err
}

// Member returns a member by ID.
func (s *Store) Member(ctx context.Context, id uuid.UUID) (access.Member, error) {
	po, err := s.members.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// MemberByName returns a member by name, ignoring case.
func (s *Store) MemberByName(ctx context.Context, name string) (access.Member, error) {
	po, err := s.db.Get[memberPO](ctx, "SELECT * FROM members WHERE lower(name) = lower(@name)", cask.Args{"name": name})
	return po.domain(), mapErr(err)
}

// WardUsers returns the IDs of the ward users and machines of an app who have
// a member that is not turned off, or that has keys which are not revoked.
func (s *Store) WardUsers(ctx context.Context, appID string) ([]string, error) {
	return s.db.List[string](ctx, `SELECT ward_user_id FROM members WHERE ward_app_id = @app AND ward_user_id <> '' AND `+open+` ORDER BY ward_user_id`, cask.Args{"app": appID})
}

// open is a member that is not turned off, or that has keys which are not revoked.
const open = `(NOT disabled OR EXISTS (SELECT 1 FROM keys WHERE member_id = members.id AND revoked_at IS NULL))`

// WardMachines returns the IDs of the machines of an app that a ward user owns
// and that have a member as WardUsers returns them.
func (s *Store) WardMachines(ctx context.Context, appID, ownerID string) ([]string, error) {
	return s.db.List[string](ctx, `SELECT ward_user_id FROM members WHERE ward_app_id = @app AND ward_owner_id = @owner AND ward_owner_id <> ''
		AND `+open+` ORDER BY ward_user_id`, cask.Args{"app": appID, "owner": ownerID})
}

// WardAdminsAndMachines returns the admins and the machines among the members
// whom WardUsers returns.
func (s *Store) WardAdminsAndMachines(ctx context.Context, appID string) ([]access.Member, error) {
	rows, err := s.db.List[memberPO](ctx, `SELECT * FROM members WHERE ward_app_id = @app AND ward_user_id <> ''
		AND (role = 'admin' OR starts_with(ward_user_id, @machine)) AND `+open+` ORDER BY ward_user_id`, cask.Args{"app": appID, "machine": access.MachinePrefix})
	return mapRows(rows, memberPO.domain), err
}

// SetWardOwner writes who owns the machine that a member stands for.
func (s *Store) SetWardOwner(ctx context.Context, id uuid.UUID, ownerID string) error {
	_, err := s.db.Exec(ctx, "UPDATE members SET ward_owner_id = @owner, updated_at = @t WHERE id = @id", cask.Args{"id": id, "owner": ownerID, "t": s.stamp()})
	return mapErr(err)
}

// UsableKeys returns how many keys of a member are not revoked.
func (s *Store) UsableKeys(ctx context.Context, id uuid.UUID) (int, error) {
	return s.db.Get[int](ctx, "SELECT count(*) FROM keys WHERE member_id = @id AND revoked_at IS NULL", cask.Args{"id": id})
}

// MemberByWard returns the member of a ward user.
func (s *Store) MemberByWard(ctx context.Context, appID, userID string) (access.Member, error) {
	po, err := s.db.Get[memberPO](ctx, "SELECT * FROM members WHERE ward_app_id = @app AND ward_user_id = @user AND ward_user_id <> ''", cask.Args{"app": appID, "user": userID})
	return po.domain(), mapErr(err)
}

// WardMember returns the member of a ward user, or access.ErrDeleted for one
// that ward deleted, whether or not they have a member.
func (s *Store) WardMember(ctx context.Context, appID, userID string) (access.Member, error) {
	if gone, err := s.wardDeleted(ctx, appID, userID); err != nil || gone {
		return access.Member{}, cmp.Or(err, access.ErrDeleted)
	}
	return s.MemberByWard(ctx, appID, userID)
}

// everybody is the user ID in ward_deletions that stands for a whole app that ward
// deleted.
const everybody = ""

func (s *Store) wardDeleted(ctx context.Context, appID, userID string) (bool, error) {
	return s.db.Get[bool](ctx, "SELECT EXISTS (SELECT 1 FROM ward_deletions WHERE ward_app_id = @app AND ward_user_id IN (@user, ''))", cask.Args{"app": appID, "user": userID})
}

// WardDeletion returns when ward last told of the deletion of a user, or
// domain.ErrNotFound. It is never the same after another word of ward's that it
// deleted or disabled the user.
func (s *Store) WardDeletion(ctx context.Context, appID, userID string) (time.Time, error) {
	at, err := s.db.Get[time.Time](ctx, "SELECT deleted_at FROM ward_deletions WHERE ward_app_id = @app AND ward_user_id = @user", cask.Args{"app": appID, "user": userID})
	return at, mapErr(err)
}

// ForgetWardDeletion forgets that ward deleted a user, as it told at that time.
// It is domain.ErrNotFound when ward told since that it deleted or disabled
// them, or never did.
func (s *Store) ForgetWardDeletion(ctx context.Context, appID, userID string, at time.Time) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		if err := s.lockWardUser(ctx, appID, userID); err != nil {
			return err
		}
		res, err := s.db.Exec(ctx, "DELETE FROM ward_deletions WHERE ward_app_id = @app AND ward_user_id = @user AND deleted_at = @at", cask.Args{"app": appID, "user": userID, "at": at})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, domain.ErrNotFound)
		}
		return nil
	})
}

// WardDeleted returns those of members whose users ward deleted.
func (s *Store) WardDeleted(ctx context.Context, members []uuid.UUID) ([]uuid.UUID, error) {
	return s.db.List[uuid.UUID](ctx, `SELECT m.id FROM members m JOIN ward_deletions d ON d.ward_app_id = m.ward_app_id AND d.ward_user_id = m.ward_user_id
		WHERE m.id IN (@ids)`, cask.Args{"ids": members})
}

// lockWardUser puts what makes the member of a ward user and what ends it one
// after the other, also while there is no member to lock.
func (s *Store) lockWardUser(ctx context.Context, appID, userID string) error {
	_, err := s.db.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(@key, 0))", cask.Args{"key": wardKey(appID, userID)})
	return err
}

func wardKey(appID, userID string) string { return "weir/ward/" + appID + "/" + userID }

// CreateWardMember inserts m, the member of a ward user, and reports true. It
// returns the member there is when another call made one meanwhile, and
// access.ErrDeleted when ward deleted the user.
func (s *Store) CreateWardMember(ctx context.Context, m access.Member) (made access.Member, created bool, err error) {
	err = s.Tx(ctx, func(ctx context.Context) error {
		// The app first, as whoever deletes it waits for the members being made.
		if _, err := s.db.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended(@key, 0))", cask.Args{"key": wardKey(m.WardAppID, everybody)}); err != nil {
			return err
		}
		if err := s.lockWardUser(ctx, m.WardAppID, m.WardUserID); err != nil {
			return err
		}
		var err error
		if made, err = s.WardMember(ctx, m.WardAppID, m.WardUserID); !errors.Is(err, domain.ErrNotFound) {
			created = false
			return err
		}
		made, created = m, true
		return s.CreateMember(ctx, &made)
	})
	return made, created && err == nil, err
}

// SetSignIn writes the role, the email and the owner that a sign-in brought, and
// nothing else. A member that was turned off or deleted meanwhile is
// domain.ErrNotFound, and stays as it is.
func (s *Store) SetSignIn(ctx context.Context, id uuid.UUID, role access.Role, email, ownerID string) error {
	res, err := s.db.Exec(ctx, "UPDATE members SET role = @role, email = @email, ward_owner_id = @owner, updated_at = @t WHERE id = @id AND NOT disabled",
		cask.Args{"id": id, "role": string(role), "email": email, "owner": ownerID, "t": s.stamp()})
	if err != nil {
		return mapErr(err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, domain.ErrNotFound)
	}
	return nil
}

// SetWardEmail writes the email of a ward user to their member, if there is
// one that is not turned off.
func (s *Store) SetWardEmail(ctx context.Context, appID, userID, email string) error {
	_, err := s.db.Exec(ctx, `UPDATE members SET email = @email, updated_at = @t
		WHERE ward_app_id = @app AND ward_user_id = @user AND ward_user_id <> '' AND NOT disabled AND email <> @email`,
		cask.Args{"app": appID, "user": userID, "email": email, "t": s.stamp()})
	return mapErr(err)
}

// DemoteWardUser takes the admin right from the member of a ward user, also
// from one that is turned off, who would have it again once turned on.
func (s *Store) DemoteWardUser(ctx context.Context, appID, userID string) error {
	_, err := s.db.Exec(ctx, `UPDATE members SET role = 'member', updated_at = @t
		WHERE ward_app_id = @app AND ward_user_id = @user AND ward_user_id <> '' AND role = 'admin'`,
		cask.Args{"app": appID, "user": userID, "t": s.stamp()})
	return mapErr(err)
}

// EndWardApp implements identity.Repository.
func (s *Store) EndWardApp(ctx context.Context, appID string, deleted bool, entry func(id uuid.UUID, name string) audit.Entry) ([]string, error) {
	var names []string
	err := s.Tx(ctx, func(ctx context.Context) error {
		names = nil // a retried transaction starts over
		if appID == "" {
			return nil
		}
		if err := s.lockWardUser(ctx, appID, everybody); err != nil {
			return err
		}
		args := cask.Args{"app": appID, "default": app.DefaultID, "t": s.stamp()}
		if deleted {
			if _, err := s.db.Exec(ctx, "INSERT INTO ward_deletions (ward_app_id, ward_user_id, deleted_at) VALUES (@app, '', @t) ON CONFLICT DO NOTHING", args); err != nil {
				return err
			}
		}
		const linked = "ward_app_id = @app AND NOT disabled AND id <> @default"
		if some, err := s.db.Get[bool](ctx, "SELECT EXISTS (SELECT 1 FROM applications WHERE "+linked+")", args); err != nil || !some {
			return err
		}
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		args["revision"] = rev
		rows, err := s.db.List[struct {
			ID   uuid.UUID `db:"id"`
			Name string    `db:"name"`
		}](ctx, "UPDATE applications SET disabled = true, revision = @revision, updated_at = @t WHERE "+linked+" RETURNING id, name", args)
		if err != nil {
			return err
		}
		for _, a := range rows {
			e := entry(a.ID, a.Name)
			if e.Detail == nil {
				e.Detail = map[string]any{}
			}
			e.Detail["revision"] = rev
			if err := s.Audit(ctx, e); err != nil {
				return err
			}
			names = append(names, a.Name)
		}
		return nil
	})
	return names, mapErr(err)
}

// EndWardUser turns the member of a ward user off and revokes all their keys,
// those of a member that was turned off before included, and with deleted
// notes that ward deleted the user, for good. Whoever is about to forget that
// ward deleted them, by WardDeletion of before, no longer can. It writes the audit entry that
// entry makes of the member, with a new revision, and returns the member and
// the keys. When there is nothing to end, the member has no ID.
func (s *Store) EndWardUser(ctx context.Context, appID, userID string, deleted bool, entry func(access.Member) audit.Entry) (access.Member, []string, error) {
	var ended access.Member
	var ids []string
	err := s.Tx(ctx, func(ctx context.Context) error {
		ended, ids = access.Member{}, nil // a retried transaction starts over
		if err := s.lockWardUser(ctx, appID, userID); err != nil {
			return err
		}
		args := cask.Args{"app": appID, "user": userID, "t": s.stamp()}
		// The record of a deletion is another one from here on, also when ward
		// only disabled the user and the member is off already: who asked ward
		// before, to forget the deletion, must not find it. By a microsecond, the
		// least that the database tells apart, so that the time stays true.
		note := "UPDATE ward_deletions SET deleted_at = deleted_at + interval '1 microsecond' WHERE ward_app_id = @app AND ward_user_id = @user"
		if deleted {
			note = `INSERT INTO ward_deletions AS d (ward_app_id, ward_user_id, deleted_at) VALUES (@app, @user, @t)
				ON CONFLICT (ward_app_id, ward_user_id) DO UPDATE SET deleted_at = greatest(excluded.deleted_at, d.deleted_at + interval '1 microsecond')`
		}
		if _, err := s.db.Exec(ctx, note, args); err != nil {
			return err
		}
		if open, err := s.db.Get[bool](ctx, `SELECT EXISTS (SELECT 1 FROM members m WHERE ward_app_id = @app AND ward_user_id = @user AND ward_user_id <> ''
			AND (NOT disabled OR EXISTS (SELECT 1 FROM keys WHERE member_id = m.id AND revoked_at IS NULL)))`, args); err != nil || !open {
			return err
		}
		// The revision is locked first, as WriteKey does: a key that is being
		// made is found here, or finds the member turned off.
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		po, err := s.db.Get[memberPO](ctx, "UPDATE members SET disabled = true, updated_at = @t WHERE ward_app_id = @app AND ward_user_id = @user RETURNING *", args)
		if errors.Is(err, cask.ErrNotFound) {
			return nil // an admin deleted the member meanwhile
		}
		if err != nil {
			return err
		}
		ended = po.domain()
		if ids, err = s.db.List[string](ctx, "UPDATE keys SET revoked_at = @t WHERE member_id = @id AND revoked_at IS NULL RETURNING id", cask.Args{"id": po.ID, "t": args["t"]}); err != nil {
			return err
		}
		e := entry(ended)
		if e.Detail == nil {
			e.Detail = map[string]any{}
		}
		e.Detail["revision"], e.Detail["keys_revoked"] = rev, ids
		return s.Audit(ctx, e)
	})
	return ended, ids, err
}

// CreateMember inserts m, setting its ID and times.
func (s *Store) CreateMember(ctx context.Context, m *access.Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.ID = uuid.NewV7()
	m.CreatedAt = s.stamp()
	m.UpdatedAt = m.CreatedAt
	po := memberRow(m)
	return mapErr(s.members.Insert(ctx, &po))
}

// LockMember returns a member as it is now, and holds off every other change
// of it until the transaction of ctx ends.
func (s *Store) LockMember(ctx context.Context, id uuid.UUID) (access.Member, error) {
	po, err := s.db.Get[memberPO](ctx, "SELECT * FROM members WHERE id = @id FOR UPDATE", cask.Args{"id": id})
	return po.domain(), mapErr(err)
}

// UpdateMember writes all of m. Read it with LockMember, in the same
// transaction: it would undo what was changed since, such as that ward
// deleted the user.
func (s *Store) UpdateMember(ctx context.Context, m *access.Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.UpdatedAt = s.stamp()
	po := memberRow(m)
	return mapErr(s.members.Update(ctx, &po, &po.Name, &po.Email, &po.Avatar, &po.Role, &po.Disabled, &po.MaxConcurrency, &po.WardAppID, &po.WardUserID, &po.UpdatedAt))
}

// UpdateProfile writes what a member may change of their own: name,
// email and picture. Changes of role or state go through UpdateMember.
func (s *Store) UpdateProfile(ctx context.Context, m *access.Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	res, err := s.db.Exec(ctx, "UPDATE members SET name=@name, email=@email, avatar=@avatar WHERE id=@id",
		cask.Args{"id": m.ID, "name": m.Name, "email": m.Email, "avatar": m.Avatar})
	if err != nil {
		return mapErr(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteMember deletes a member and its keys.
func (s *Store) DeleteMember(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.members.Delete(ctx, id))
}

// CountAdmins counts the enabled admin members.
func (s *Store) CountAdmins(ctx context.Context) (int64, error) {
	return s.members.Count(ctx, cask.Args{"role": string(access.RoleAdmin), "disabled": false})
}
