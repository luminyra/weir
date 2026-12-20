package apps

import (
	"context"
	"time"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/access"
)

// UpdateKey applies Patch to the key ID as of Now, which only an admin
// may do. A caller cannot revoke, expire, disable or demote their own
// key, nor move it to another member.
type UpdateKey struct {
	changes.Actor
	ID string
	Patch
	Now time.Time
}

type updateKey struct{ c *Keys }

func (h updateKey) Handle(ctx context.Context, in UpdateKey) (access.Key, error) {
	return h.c.update(ctx, in.By, in.ID, in.Patch, in.Now)
}
