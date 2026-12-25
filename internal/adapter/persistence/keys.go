package persistence

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

type keyPO struct {
	ApplicationID  uuid.UUID           `db:"application_id"`
	DenyAll        bool                `db:"deny_all"`
	Disabled       bool                `db:"disabled"`
	ID             string              `db:"id,pk"`
	Hash           []byte              `db:"hash"`
	Name           string              `db:"name"`
	MemberID       uuid.UUID           `db:"member_id"`
	ProjectID      *uuid.UUID          `db:"project_id"`
	Admin          bool                `db:"admin"`
	EndUsers       bool                `db:"end_users"`
	Allowed        cask.JSON[[]string] `db:"allowed"`
	RPM            int                 `db:"rpm"`
	TPM            int                 `db:"tpm"`
	MaxConcurrency int                 `db:"max_concurrency"`
	ExpiresAt      *time.Time          `db:"expires_at"`
	RevokedAt      *time.Time          `db:"revoked_at"`
	LastUsedAt     *time.Time          `db:"last_used_at"`
	CreatedAt      time.Time           `db:"created_at"`
}

func (po keyPO) domain() access.Key {
	k := access.Key{
		ID: po.ID, Name: po.Name, MemberID: po.MemberID, ProjectID: po.ProjectID, Admin: po.Admin, EndUsers: po.EndUsers, ApplicationID: po.ApplicationID, DenyAll: po.DenyAll,
		Disabled: po.Disabled, Allowed: po.Allowed.V, RPM: po.RPM, TPM: po.TPM, MaxConcurrency: po.MaxConcurrency, ExpiresAt: po.ExpiresAt, RevokedAt: po.RevokedAt,
		LastUsedAt: po.LastUsedAt, CreatedAt: po.CreatedAt,
	}
	copy(k.Hash[:], po.Hash)
	return k
}

func keyRow(k *access.Key) keyPO {
	allowed := k.Allowed
	if allowed == nil {
		allowed = []string{}
	}
	return keyPO{
		ID: k.ID, Hash: k.Hash[:], Name: k.Name, MemberID: k.MemberID, ProjectID: k.ProjectID, Admin: k.Admin, EndUsers: k.EndUsers, ApplicationID: k.ApplicationID, DenyAll: k.DenyAll,
		Disabled: k.Disabled, Allowed: cask.JSON[[]string]{V: allowed}, RPM: k.RPM, TPM: k.TPM, MaxConcurrency: k.MaxConcurrency, ExpiresAt: k.ExpiresAt, RevokedAt: k.RevokedAt,
		LastUsedAt: k.LastUsedAt, CreatedAt: k.CreatedAt,
	}
}

// Key returns a key by ID.
func (s *Store) Key(ctx context.Context, id string) (access.Key, error) {
	po, err := s.apiKeys.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// memberOn fails for a member that is turned off, and keeps one that is not
// from being turned off until the transaction of ctx ends: whoever turns them
// off then finds the key that is being written.
func (s *Store) memberOn(ctx context.Context, id uuid.UUID) error {
	disabled, err := s.db.Get[bool](ctx, "SELECT disabled FROM members WHERE id = @id FOR SHARE", cask.Args{"id": id})
	switch {
	case errors.Is(err, cask.ErrNotFound):
		return domain.Invalid("member_id", "names no member")
	case err != nil:
		return mapErr(err)
	case disabled:
		return domain.Invalid("member", "is disabled: only a member who is not can have a key")
	}
	return nil
}

// CreateKey inserts k, whose ID and hash the caller set. Its member must not
// be turned off.
func (s *Store) CreateKey(ctx context.Context, k *access.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	if k.ApplicationID == (uuid.UUID{}) {
		k.ApplicationID = app.DefaultID
	}
	k.CreatedAt = s.stamp()
	return s.Tx(ctx, func(ctx context.Context) error {
		if err := s.memberOn(ctx, k.MemberID); err != nil {
			return err
		}
		po := keyRow(k)
		return keyErr(s.apiKeys.Insert(ctx, &po))
	})
}

// UpdateKey writes the settable fields of k: member, application, name,
// project, admin, model grants, traffic limits, expiry, revocation and
// the disabled flag.
func (s *Store) UpdateKey(ctx context.Context, k *access.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	po := keyRow(k)
	return keyErr(s.apiKeys.Update(ctx, &po, &po.MemberID, &po.ApplicationID, &po.Name, &po.ProjectID, &po.Admin, &po.EndUsers, &po.DenyAll, &po.Disabled,
		&po.Allowed, &po.RPM, &po.TPM, &po.MaxConcurrency, &po.ExpiresAt, &po.RevokedAt))
}

// keyErr maps a write's error: a foreign key that names nothing becomes
// an invalid field, the member, application or project it names.
func keyErr(err error) error {
	if err == nil || !isForeignKey(err) {
		return mapErr(err)
	}
	constraint := ""
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		constraint = pg.ConstraintName
	}
	switch {
	case strings.Contains(constraint, "member"):
		return domain.Invalid("member_id", "names no member")
	case strings.Contains(constraint, "application"):
		return domain.Invalid("application_id", "names no application")
	case strings.Contains(constraint, "project"):
		return domain.Invalid("project_id", "names no project")
	}
	return domain.Invalid("member_id", "unknown member, application or project")
}

// DeleteKey deletes a key.
func (s *Store) DeleteKey(ctx context.Context, id string) error {
	return mapErr(s.apiKeys.Delete(ctx, id))
}

// TouchKeys records that the keys were used at t.
func (s *Store) TouchKeys(ctx context.Context, ids []string, t time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.db.Exec(ctx, "UPDATE keys SET last_used_at = @t WHERE id IN (@ids) AND (last_used_at IS NULL OR last_used_at < @t)",
		cask.Args{"t": t, "ids": ids})
	return err
}
