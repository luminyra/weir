package weir

import (
	"context"
	"log/slog"

	"github.com/luminyra/ioc"
	"github.com/luminyra/weir/internal/adapter/catalog"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/config"
)

func registerUseCases(root *ioc.Container) {
	c := root
	// The services, which the runtime binds to the gateway it builds.
	c.Provide(func(c *ioc.Container) (*compose.Services, error) {
		cfg := c.Need[*config.Config]()
		deps := compose.Deps{
			Store: c.Need[*store.Store](), Ward: cfg.Ward.Enabled(), Logger: c.Need[*slog.Logger](),
			Prices: c.Need[*pricing.Prices](), Catalog: c.Need[*catalog.Catalog](), Syncer: c.Need[*catalog.Syncer](),
			Alerts: compose.AlertSettings{Catalog: cfg.Catalog.Alert, Levels: cfg.Alerts.Levels(),
				KeyExpiryWarning: cfg.Alerts.KeyExpiryWarning, QuotaThreshold: cfg.Alerts.QuotaThreshold},
			// Each change reloads this instance's runtime, built later. The
			// container a provider gets resolves as part of its build, so
			// the root resolves it.
			Reload: func(ctx context.Context) error {
				a, err := root.Resolve[*runtime]()
				if err != nil {
					return err
				}
				return a.reload(ctx)
			},
		}
		deps.Alerts.Location, _ = cfg.Budgets.Location() // validated
		if t := c.Need[tracker](); t.Tracker != nil {
			deps.Tracker = t.Tracker
		}
		if n := c.Need[notifier](); n.Notifier != nil {
			deps.Notifier = n.Notifier
		}
		if d := c.Need[directory](); d.Directory != nil {
			deps.Wards = d.Directory
		}
		return compose.NewServices(deps), nil
	})
	// Signs ward's users in, when ward is the identity source; nil
	// otherwise.
	c.Provide(func(c *ioc.Container) (*identity.Service, error) {
		cfg := c.Need[*config.Config]().Ward
		v := c.Need[verifier]()
		if v.Verifier == nil {
			return nil, nil
		}
		return &identity.Service{Repository: c.Need[*store.Store](), Tokens: v.Verifier,
			AdminRoles: cfg.AdminRoles, MemberRoles: cfg.MemberRoles, Logger: c.Need[*slog.Logger]()}, nil
	})
}
