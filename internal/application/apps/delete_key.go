package apps

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
)

// DeleteKey deletes the key ID, which may not be the caller's.
type DeleteKey struct {
	changes.Actor
	ID string
}

// Validate refuses to delete the caller's own key.
func (c DeleteKey) Validate() error {
	if c.ID == c.By.Key {
		return domain.Invalid("key", "cannot delete the current key")
	}
	return nil
}

type deleteKey struct{ c *Keys }

func (h deleteKey) Handle(ctx context.Context, in DeleteKey) (struct{}, error) {
	_, err := h.c.write(ctx, in.By, "delete", in.ID, nil)
	return struct{}{}, err
}
