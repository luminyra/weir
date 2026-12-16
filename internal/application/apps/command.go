package apps

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// Commands runs the application commands.
type Commands struct {
	Repository Repository
	// Wards checks the ward apps that applications link to; nil refuses
	// every link. A link never grants access.
	Wards Wards
}

// Wards checks with ward that an app exists and that weir may act for it.
// The ward adapter's *Directory implements it.
type Wards interface {
	VerifyApp(ctx context.Context, issuer, appID string) error
}

// Change sets the fields of an application that are not nil.
type Change struct {
	Name             *string        `json:"name"`
	Disabled         *bool          `json:"disabled"`
	Allowed          *[]string      `json:"allowed"`
	AllowedProviders jsontext.Value `json:"allowed_providers"`
	MaxConcurrency   *int           `json:"max_concurrency"`
	WardIssuer       *string        `json:"ward_issuer"`
	WardAppID        *string        `json:"ward_app_id"`
}

// Save creates an application, when ref is empty, or changes the one ref
// names. A Ward link must be one the operator trusts.
func (c Commands) Save(ctx context.Context, actor access.Actor, ref string, change Change) (app.Application, error) {
	a := app.Application{ID: uuid.NewV7(), Allowed: []string{}, AllowedProviders: []string{"*"}}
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
	if len(change.AllowedProviders) != 0 {
		var grants []string
		if err := json.Unmarshal(change.AllowedProviders, &grants); err != nil || grants == nil {
			return app.Application{}, domain.Invalid("allowed_providers", "provide a list of provider UUIDs or [\"*\"]")
		}
		a.AllowedProviders = grants
	}
	if change.MaxConcurrency != nil {
		a.MaxConcurrency = *change.MaxConcurrency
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
	if a.WardIssuer != "" && (change.WardIssuer != nil || change.WardAppID != nil) {
		if c.Wards == nil {
			return app.Application{}, domain.Invalid("ward_app_id", "weir cannot check ward apps: set ward.address and ward.secret_keys")
		}
		if err := c.Wards.VerifyApp(ctx, a.WardIssuer, a.WardAppID); err != nil {
			return app.Application{}, fmt.Errorf("ward_app_id: %w", err)
		}
	}
	err := c.Repository.Commit(ctx, actor, action, &a)
	return a, err
}

// Delete deletes an application other than the default and the caller's.
func (c Commands) Delete(ctx context.Context, actor access.Actor, ref string) error {
	a, err := c.Repository.Application(ctx, ref)
	if err != nil {
		return err
	}
	if a.ID == app.DefaultID || a.ID == actor.Application {
		return domain.Invalid("application", "cannot delete the default or calling application")
	}
	return c.Repository.Commit(ctx, actor, "delete", &a)
}
