package apps

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// RevokeOwnKey revokes the key ID of Member's as of Now. Another
// member's key is not found.
type RevokeOwnKey struct {
	changes.Actor
	Member uuid.UUID
	ID     string
	Now    time.Time
}

type revokeOwnKey struct{ c *Keys }

func (h revokeOwnKey) Handle(ctx context.Context, in RevokeOwnKey) (access.Key, error) {
	k, err := h.c.Repository.Key(ctx, in.ID)
	if err != nil {
		return access.Key{}, err
	}
	if k.MemberID != in.Member {
		return access.Key{}, domain.ErrNotFound
	}
	revoked := true
	return h.c.update(ctx, in.By, in.ID, Patch{Revoked: &revoked}, in.Now)
}
