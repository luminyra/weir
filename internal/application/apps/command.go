package apps

import (
	"context"
	"slices"
	"uuid"

	"github.com/luminyra/weir/internal/domain"

	"github.com/luminyra/weir/internal/domain/app"
)

type Actor struct {
	Member, Application uuid.UUID
	Key                 string
}

type Repository interface {
	Reader
	// Commit checks the loaded revision and persists the change, audit and notification atomically.
	Commit(context.Context, Actor, string, *app.Application) error
}

type Commands struct {
	Repository Repository
	// TrustedWard checks an operator-verified mapping. A link never grants access.
	TrustedWard func(issuer, id string) bool
}

type Change struct {
	Name       *string   `json:"name"`
	Disabled   *bool     `json:"disabled"`
	Allowed    *[]string `json:"allowed"`
	WardIssuer *string   `json:"ward_issuer"`
	WardAppID  *string   `json:"ward_app_id"`
}

func (c Commands) Save(ctx context.Context, actor Actor, ref string, change Change) (app.Application, error) {
	a := app.Application{ID: uuid.NewV7(), Allowed: []string{}}
	action := "create"
	if ref != "" {
		var err error
		a, err = c.Repository.Application(ctx, ref)
		if err != nil {
			return app.Application{}, err
		}
		action = "update"
	}
	if change.Name != nil {
		a.Name = *change.Name
	}
	if change.Disabled != nil {
		a.Disabled = *change.Disabled
	}
	if change.Allowed != nil {
		a.Allowed = slices.Clone(*change.Allowed)
	}
	if change.WardIssuer != nil {
		a.WardIssuer = *change.WardIssuer
	}
	if change.WardAppID != nil {
		a.WardAppID = *change.WardAppID
	}
	if err := a.Validate(); err != nil {
		return app.Application{}, err
	}
	if a.Disabled && actor.Application == a.ID {
		return app.Application{}, domain.Invalid("disabled", "cannot disable your own application")
	}
	if a.WardIssuer != "" && (change.WardIssuer != nil || change.WardAppID != nil) && (c.TrustedWard == nil || !c.TrustedWard(a.WardIssuer, a.WardAppID)) {
		return app.Application{}, domain.Invalid("ward_app_id", "unverified Ward association")
	}
	err := c.Repository.Commit(ctx, actor, action, &a)
	return a, err
}

func (c Commands) Delete(ctx context.Context, actor Actor, ref string) error {
	a, err := c.Repository.Application(ctx, ref)
	if err != nil {
		return err
	}
	if a.ID == app.DefaultID || a.ID == actor.Application {
		return domain.Invalid("application", "cannot delete the default or calling application")
	}
	return c.Repository.Commit(ctx, actor, "delete", &a)
}
