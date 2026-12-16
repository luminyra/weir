package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

type keyPO struct {
	ApplicationID  uuid.UUID           `db:"application_id"`
	DenyAll        bool                `db:"deny_all"`
	ID             string              `db:"id,pk"`
	Hash           []byte              `db:"hash"`
	Name           string              `db:"name"`
	MemberID       uuid.UUID           `db:"member_id"`
	ProjectID      *uuid.UUID          `db:"project_id"`
	Admin          bool                `db:"admin"`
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
		ID: po.ID, Name: po.Name, MemberID: po.MemberID, ProjectID: po.ProjectID, Admin: po.Admin, ApplicationID: po.ApplicationID, DenyAll: po.DenyAll,
		Allowed: po.Allowed.V, RPM: po.RPM, TPM: po.TPM, MaxConcurrency: po.MaxConcurrency, ExpiresAt: po.ExpiresAt, RevokedAt: po.RevokedAt,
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
		ID: k.ID, Hash: k.Hash[:], Name: k.Name, MemberID: k.MemberID, ProjectID: k.ProjectID, Admin: k.Admin, ApplicationID: k.ApplicationID, DenyAll: k.DenyAll,
		Allowed: cask.JSON[[]string]{V: allowed}, RPM: k.RPM, TPM: k.TPM, MaxConcurrency: k.MaxConcurrency, ExpiresAt: k.ExpiresAt, RevokedAt: k.RevokedAt,
		LastUsedAt: k.LastUsedAt, CreatedAt: k.CreatedAt,
	}
}

// Key returns a key by ID.
func (s *Store) Key(ctx context.Context, id string) (access.Key, error) {
	po, err := s.apiKeys.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// CreateKey inserts k, whose ID and hash the caller set.
func (s *Store) CreateKey(ctx context.Context, k *access.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	if k.ApplicationID == (uuid.UUID{}) {
		k.ApplicationID = app.DefaultID
	}
	k.CreatedAt = s.stamp()
	po := keyRow(k)
	err := s.apiKeys.Insert(ctx, &po)
	if err != nil && isForeignKey(err) {
		return domain.Invalid("member_id", "unknown member, application or project")
	}
	return mapErr(err)
}

// UpdateKey writes the settable fields of k: name, project, admin,
// model grants, traffic limits, expiry and revocation.
func (s *Store) UpdateKey(ctx context.Context, k *access.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	po := keyRow(k)
	err := s.apiKeys.Update(ctx, &po, &po.Name, &po.ProjectID, &po.Admin, &po.DenyAll, &po.Allowed, &po.RPM, &po.TPM, &po.MaxConcurrency, &po.ExpiresAt, &po.RevokedAt)
	if err != nil && isForeignKey(err) {
		return domain.Invalid("project_id", "names no project")
	}
	return mapErr(err)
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
