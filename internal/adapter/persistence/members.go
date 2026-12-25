package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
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
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

func (po memberPO) domain() access.Member {
	return access.Member{ID: po.ID, Name: po.Name, Email: po.Email, Avatar: po.Avatar, Role: access.Role(po.Role), Disabled: po.Disabled, MaxConcurrency: po.MaxConcurrency,
		WardAppID: po.WardAppID, WardUserID: po.WardUserID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

func memberRow(m *access.Member) memberPO {
	return memberPO{ID: m.ID, Name: m.Name, Email: m.Email, Avatar: m.Avatar, Role: string(m.Role), Disabled: m.Disabled, MaxConcurrency: m.MaxConcurrency,
		WardAppID: m.WardAppID, WardUserID: m.WardUserID, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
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
// a member that is not turned off.
func (s *Store) WardUsers(ctx context.Context, appID string) ([]string, error) {
	return s.db.List[string](ctx, "SELECT ward_user_id FROM members WHERE ward_app_id = @app AND ward_user_id <> '' AND NOT disabled ORDER BY ward_user_id", cask.Args{"app": appID})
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

// DisableMember turns a member off and revokes their usable keys at t,
// with the audit entry and a new revision, and returns the revoked keys.
func (s *Store) DisableMember(ctx context.Context, id uuid.UUID, t time.Time, e audit.Entry) ([]string, error) {
	var ids []string
	err := s.Tx(ctx, func(ctx context.Context) error {
		stamp := t.UTC().Truncate(time.Microsecond)
		res, err := s.db.Exec(ctx, "UPDATE members SET disabled = true, updated_at = @t WHERE id = @id", cask.Args{"id": id, "t": stamp})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return domain.ErrNotFound
		}
		rows, err := s.db.List[struct {
			ID string `db:"id"`
		}](ctx, "UPDATE keys SET revoked_at = @t WHERE member_id = @id AND revoked_at IS NULL RETURNING id", cask.Args{"id": id, "t": stamp})
		if err != nil {
			return err
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		if e.Detail == nil {
			e.Detail = map[string]any{}
		}
		e.Detail["revision"], e.Detail["keys_revoked"] = rev, ids
		return s.Audit(ctx, e)
	})
	return ids, err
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

// UpdateMember writes m.
func (s *Store) UpdateMember(ctx context.Context, m *access.Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.UpdatedAt = s.stamp()
	po := memberRow(m)
	return mapErr(s.members.Update(ctx, &po, &po.Name, &po.Email, &po.Avatar, &po.Role, &po.Disabled, &po.MaxConcurrency, &po.WardAppID, &po.WardUserID, &po.UpdatedAt))
}

// UpdateProfile writes what a member may change of their own: name,
// email and picture. It leaves updated_at alone, which console sessions
// are bound to, so that editing one's profile does not sign one out;
// changes of role or state go through UpdateMember, which ends them.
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
