package weir

import (
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/telemetry"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/port/gateway"
)

func registerUseCases(root *ioc.Container) {
	c := root
	// The services, which the runtime binds to the gateway it builds.
	c.Provide(func(c *ioc.Container) (*compose.Services, error) {
		cfg := c.Need[*config.Config]()
		deps := compose.Deps{
			DefaultRPM: cfg.Gateway.DefaultRPM,
			DefaultTPM: cfg.Gateway.DefaultTPM, SelfServiceApps: cfg.Ward.SelfServiceApps,
			Moderation: cfg.Safety.Moderation.Enabled,
			MCP:        c.Need[mcpCatalog]().Catalog, MCPPrivate: cfg.MCP.AllowPrivateNetworks,
			Store: c.Need[*persistence.Store](), Ward: cfg.Ward.Enabled(), Logger: c.Need[*slog.Logger](),
			Instruments: c.Need[*telemetry.Instruments](),
			Prices:      c.Need[*pricing.Prices](), Catalog: c.Need[*catalog.Catalog](), Syncer: c.Need[*catalog.Syncer](),
			Clients: c.Need[*clients]().get,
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
			deps.Wards, deps.WardUsers = d.Directory, d.Directory
		}
		return compose.NewServices(deps), nil
	})
	// Routing, which every model API shares: the snapshot served, with an
	// empty configuration until the database is set up, the targets'
	// health, the quotas and the sessions of sticky routes.
	c.Provide(func(c *ioc.Container) (*inference.Router, error) {
		cfg, st := c.Need[*config.Config](), c.Need[*persistence.Store]()
		o := inference.RouterOptions{
			Prices: c.Need[*pricing.Prices](), Catalog: c.Need[*catalog.Catalog](), Quota: quota.Reader{},
			MaxSessions: cfg.Gateway.MaxSessions, Logger: c.Need[*slog.Logger](),
			Tracer: c.Need[*telemetry.Instruments]().TracerProvider().Tracer(gateway.Instrumentation),
		}
		// Fail briefly on isolated tunnel outages, keeping exponential recovery for sustained failures.
		o.Outlier.BaseEjection = 10 * time.Second
		o.Outlier.MaxEjection = time.Minute
		o.Outlier = c.Need[*otelresil.Metrics]().OutlierConfig("upstream", o.Outlier)
		if cfg.Gateway.ShareSessions {
			o.Sessions = st
		}
		return inference.NewRouter(inference.Build(inference.Data{}, c.Need[*provider.Wire](), c.Need[*clients]().get), o)
	})
	// Reads the providers' quotas, under a lease so that one instance
	// reads.
	c.Provide(func(c *ioc.Container) (*inference.QuotaPoller, error) {
		cfg, st := c.Need[*config.Config](), c.Need[*persistence.Store]()
		lease := leases{st: st, name: quotaLease, instance: c.Need[instance]()}
		return c.Need[*inference.Router]().NewQuotaPoller(inference.QuotaOptions{
			Interval: cfg.Quota.Interval, Refresh: cfg.Quota.Refresh, Timeout: cfg.Quota.Timeout,
			Save: st.SaveQuota, Read: c.Need[*compose.Services]().Watch.QuotaRead, Lease: lease.claim,
			Spend: st, CNYPerUSD: c.Need[*pricing.Prices]().CNYPerUSD, Auth: quotaAuth(cfg, st),
		}), nil
	})
	// Sums the spending of the credentials with a spend cap, in each
	// instance, so that routing reads it without the database.
	c.Provide(func(c *ioc.Container) (*inference.SpendCaps, error) {
		cfg := c.Need[*config.Config]()
		loc, _ := cfg.Budgets.Location() // validated
		return c.Need[*inference.Router]().NewSpendCaps(inference.SpendCapOptions{
			Reader: c.Need[*persistence.Store](), Location: loc, Capped: c.Need[*compose.Services]().Watch.SpendCapped,
		}), nil
	})
	// Signs ward's users in, when ward is the identity source; nil
	// otherwise.
	c.Provide(func(c *ioc.Container) (*identity.Service, error) {
		cfg := c.Need[*config.Config]().Ward
		v := c.Need[verifier]()
		if v.Verifier == nil {
			return nil, nil
		}
		return &identity.Service{Repository: c.Need[*persistence.Store](), Tokens: v.Verifier, Apps: cfg.Apps,
			AdminRoles: cfg.AdminRoles, MemberRoles: cfg.MemberRoles, AdminOnlyApps: cfg.AdminOnlyApps, UsageRoles: cfg.UsageRoles, Logger: c.Need[*slog.Logger]()}, nil
	})
}
