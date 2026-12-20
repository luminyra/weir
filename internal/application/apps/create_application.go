package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/app"
)

// CreateApplication adds an application with the fields Change sets. It
// grants every provider unless Change says otherwise.
type CreateApplication struct {
	changes.Actor
	Change
}

type createApplication struct{ c *Commands }

func (h createApplication) Handle(ctx context.Context, in CreateApplication) (app.Application, error) {
	a := app.Application{ID: uuid.NewV7(), Allowed: []string{}, AllowedProviders: []string{"*"}}
	if err := h.c.apply(ctx, in.By, &a, in.Change); err != nil {
		return app.Application{}, err
	}
	if err := h.c.write(ctx, in.By, "create", &a); err != nil {
		return app.Application{}, err
	}
	return a, nil
}
