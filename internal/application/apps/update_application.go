package apps

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/app"
)

// UpdateApplication sets the fields Change sets on the application Ref
// names, by ID or name. Callers cannot disable their own application; a
// new ward link must be one ward confirms.
type UpdateApplication struct {
	changes.Actor
	Ref string
	Change
}

type updateApplication struct{ c *Commands }

func (h updateApplication) Handle(ctx context.Context, in UpdateApplication) (app.Application, error) {
	a, err := h.c.Repository.Application(ctx, in.Ref)
	if err != nil {
		return app.Application{}, err
	}
	if err := h.c.apply(ctx, in.By, &a, in.Change); err != nil {
		return app.Application{}, err
	}
	if err := h.c.write(ctx, in.By, "update", &a); err != nil {
		return app.Application{}, err
	}
	return a, nil
}
