package apps

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"sync"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

// Commands runs the application commands. Each is a writ command in a
// file of its own (create_application.go, ...), built once in the layers
// that package changes describes, so that a change, its workspace
// revision and its audit entry commit in one transaction.
type Commands struct {
	Repository Repository
	// Wards checks the ward apps that applications link to; nil refuses
	// every link. A link never grants access.
	Wards   Wards
	Changes Changes
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  struct {
		create writ.Command[CreateApplication, app.Application]
		update writ.Command[UpdateApplication, app.Application]
		delete writ.Command[DeleteApplication, struct{}]
	}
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
	// SafetyPolicy is a policy's ID, or null for none.
	SafetyPolicy jsontext.Value `json:"safety_policy"`
	DurableUsage *bool          `json:"durable_usage"`
	WardIssuer   *string        `json:"ward_issuer"`
	WardAppID    *string        `json:"ward_app_id"`
}

// grants reads the provider grants the change sets, nil when it sets
// none.
func (c Change) grants() ([]string, error) {
	if len(c.AllowedProviders) == 0 {
		return nil, nil
	}
	var grants []string
	if err := json.Unmarshal(c.AllowedProviders, &grants); err != nil || grants == nil {
		return nil, domain.Invalid("allowed_providers", "provide a list of provider UUIDs or [\"*\"]")
	}
	return grants, nil
}

// Validate checks the provider grants; the changed application is
// validated as a whole by the command.
func (c Change) Validate() error {
	_, err := c.grants()
	return err
}

func (c *Commands) commands() *Commands {
	c.once.Do(func() {
		layers := changes.Layers(c.Layers, c.Changes.Commit(), true)
		c.cmd.create = writ.NewCommand("apps.CreateApplication", createApplication{c}, layers...)
		c.cmd.update = writ.NewCommand("apps.UpdateApplication", updateApplication{c}, layers...)
		c.cmd.delete = writ.NewCommand("apps.DeleteApplication", deleteApplication{c}, layers...)
	})
	return c
}

// Save creates an application, when ref is empty, or changes the one ref
// names. A Ward link must be one the operator trusts.
func (c *Commands) Save(ctx context.Context, actor access.Actor, ref string, change Change) (app.Application, error) {
	if ref == "" {
		return c.commands().cmd.create.Handle(ctx, CreateApplication{By: actor, Change: change})
	}
	return c.commands().cmd.update.Handle(ctx, UpdateApplication{By: actor, Ref: ref, Change: change})
}

// Delete deletes an application other than the default and the caller's.
func (c *Commands) Delete(ctx context.Context, actor access.Actor, ref string) error {
	_, err := c.commands().cmd.delete.Handle(ctx, DeleteApplication{By: actor, Ref: ref})
	return err
}

// apply sets change on a and checks the result for actor, asking ward
// about a link the change sets.
func (c *Commands) apply(ctx context.Context, actor access.Actor, a *app.Application, change Change) error {
	if change.Name != nil {
		a.Name = *change.Name
	}
	if change.Disabled != nil {
		a.Disabled = *change.Disabled
	}
	if change.Allowed != nil {
		a.Allowed = slices.Clone(*change.Allowed)
	}
	grants, err := change.grants()
	if err != nil {
		return err
	}
	if grants != nil {
		a.AllowedProviders = grants
	}
	if change.MaxConcurrency != nil {
		a.MaxConcurrency = *change.MaxConcurrency
	}
	if len(change.SafetyPolicy) > 0 {
		a.SafetyPolicy = nil
		if err := json.Unmarshal(change.SafetyPolicy, &a.SafetyPolicy); err != nil {
			return domain.Invalid("safety_policy", "provide a policy's ID or null")
		}
	}
	if change.DurableUsage != nil {
		a.DurableUsage = *change.DurableUsage
	}
	if change.WardIssuer != nil {
		a.WardIssuer = *change.WardIssuer
	}
	if change.WardAppID != nil {
		a.WardAppID = *change.WardAppID
	}
	if err := a.Validate(); err != nil {
		return err
	}
	if a.Disabled && actor.Application == a.ID {
		return domain.Invalid("disabled", "cannot disable your own application")
	}
	if a.WardIssuer != "" && (change.WardIssuer != nil || change.WardAppID != nil) {
		if c.Wards == nil {
			return domain.Invalid("ward_app_id", "weir cannot check ward apps: set ward.address and ward.secret_keys")
		}
		if err := c.Wards.VerifyApp(ctx, a.WardIssuer, a.WardAppID); err != nil {
			return fmt.Errorf("ward_app_id: %w", err)
		}
	}
	return nil
}

// write writes a change of an application and raises it.
func (c *Commands) write(ctx context.Context, actor access.Actor, action string, a *app.Application) error {
	if err := c.Repository.WriteApplication(ctx, action, a); err != nil {
		return err
	}
	changes.Raise(ctx, actor, action, "application", a.ID.String(), map[string]any{"name": a.Name, "disabled": a.Disabled,
		"allowed": a.Allowed, "allowed_providers": a.AllowedProviders, "max_concurrency": a.MaxConcurrency, "safety_policy": a.SafetyPolicy, "durable_usage": a.DurableUsage,
		"ward_issuer": a.WardIssuer, "ward_app_id": a.WardAppID, "revision": a.Revision})
	return nil
}
