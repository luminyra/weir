package apps

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/app"
)

// DeleteApplication deletes the application Ref names, by ID or name,
// which may be neither the default application nor the caller's.
type DeleteApplication struct {
	changes.Actor
	Ref string
}

type deleteApplication struct{ c *Commands }

func (h deleteApplication) Handle(ctx context.Context, in DeleteApplication) (struct{}, error) {
	a, err := h.c.Repository.Application(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if a.ID == app.DefaultID || a.ID == in.By.Application {
		return struct{}{}, domain.Invalid("application", "cannot delete the default or calling application")
	}
	return struct{}{}, h.c.write(ctx, in.By, "delete", &a)
}
