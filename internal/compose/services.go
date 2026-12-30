// Package compose builds weir's application services over its adapters,
// for the composition root in internal/weir and for the tests that drive
// the admin API.
package compose

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/application/alerting"
	"github.com/luminyra/weir/internal/application/apps"
	"github.com/luminyra/weir/internal/application/budgets"
	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/application/safety"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/gateway"
)

// Deps are what the application services are built from. Only Store is
// required.
type Deps struct {
	Store *persistence.Store
	// Wards checks the ward apps that applications link to; nil refuses
	// links.
	Wards apps.Wards
	// WardUsers says whether ward has a user and lets them in, to let one in again whom weir takes
	// for deleted; nil refuses that.
	WardUsers members.Wards
	// Ward is set when ward signs members in.
	Ward       bool
	DefaultRPM int
	DefaultTPM int
	// SelfServiceApps are the ward apps whose members make keys for themselves.
	SelfServiceApps []string
	// Reload applies the database configuration in this process after a
	// change; other processes reload on the notification.
	Reload func(context.Context) error
	Logger *slog.Logger
	// Instruments trace and measure the commands; nil leaves them
	// untraced.
	Instruments *telemetry.Instruments
	// Tracker enforces budgets; nil when budgets are off.
	Tracker *budget.Tracker
	// Notifier sends alerts; nil when alerts are off.
	Notifier alerting.Notifier
	// Prices, Catalog and Syncer show and sync what weir knows of
	// models; each may be nil.
	Prices  *pricing.Prices
	Catalog *catalog.Catalog
	Syncer  routes.Syncer
	// Clients returns the HTTP client for a proxy URL, for provider
	// tests; nil uses each provider's running client.
	Clients func(proxy string) (*http.Client, error)
	// Moderation is set when the configuration has a moderation endpoint.
	Moderation bool
	// MCP keeps the tools of the MCP servers; nil when the MCP gateway is
	// off. MCPPrivate lets the servers lie on private networks.
	MCP        *mcp.Catalog
	MCPPrivate bool
	// Alerts configures the alert jobs and the catalog alert.
	Alerts AlertSettings
}

// AlertSettings configure the alerts nobody asks for.
type AlertSettings struct {
	// Catalog alerts when a sync changes a catalog.
	Catalog bool
	// Levels are the budget thresholds in percent, highest first.
	Levels []int
	// Location is the budget time zone.
	Location         *time.Location
	KeyExpiryWarning time.Duration
	QuotaThreshold   int
}

// Services are weir's application services.
type Services struct {
	Gateways    *gateways.Service
	Changes     *changes.Service
	Members     *members.Service
	AppCommands *apps.Commands
	AppQueries  apps.Queries
	Keys        *apps.Keys
	Providers   *providers.Service
	Routes      *routes.Service
	Budgets     *budgets.Service
	Alerts      *alerting.Endpoints
	Safety      *safety.Policies
	MCP         *mcp.Servers
	Watch       *alerting.Watch
	Reports     *reports.Service
}

// NewServices builds the application services over the store. Call
// [Services.Bind] once the gateway is built.
func NewServices(d Deps) *Services {
	st := d.Store
	sender := &alerting.Sender{Notifier: d.Notifier, Logger: d.Logger}
	s := &Services{Changes: &changes.Service{Store: st, Reload: d.Reload, Logger: d.Logger}}
	layers := commandLayers(d)
	s.Gateways = gateways.New(st, s.Changes, layers)
	s.Members = &members.Service{Repo: st, Changes: s.Changes, Prefix: gateway.KeyPrefix, Ward: d.Ward, Wards: d.WardUsers, Layers: layers}
	s.AppCommands = &apps.Commands{Repository: st, Wards: d.Wards, Changes: s.Changes, Layers: layers}
	s.AppQueries = apps.Queries{Reader: st}
	s.Keys = &apps.Keys{DefaultRPM: d.DefaultRPM, DefaultTPM: d.DefaultTPM, SelfServiceApps: d.SelfServiceApps, Repository: st, Directory: s.Members, Prefix: gateway.KeyPrefix, Ward: d.Ward,
		Changes: s.Changes, Layers: layers}
	s.Providers = &providers.Service{Repo: st, Endpoints: provider.Resolver{}, Alerts: sender, Changes: s.Changes, Clients: d.Clients, Layers: layers}
	s.Routes = &routes.Service{Repo: st, Endpoints: provider.Resolver{}, Syncer: d.Syncer, Alerts: sender, Changes: s.Changes,
		AlertCatalog: d.Alerts.Catalog, Logger: d.Logger, Layers: layers}
	if d.Prices != nil {
		s.Routes.Prices, s.Routes.Presets = d.Prices, d.Prices
	}
	if d.Catalog != nil {
		s.Routes.Catalog = d.Catalog
	}
	s.Budgets = &budgets.Service{Repo: st, Directory: s.Members, Changes: s.Changes, Layers: layers}
	s.Alerts = &alerting.Endpoints{Repo: st, Sender: sender, Changes: s.Changes, Layers: layers}
	s.Safety = &safety.Policies{Repo: st, Moderation: d.Moderation, Changes: s.Changes, Layers: layers}
	s.MCP = &mcp.Servers{Repo: st, Directory: s.Members, Catalog: d.MCP, AllowPrivateNetworks: d.MCPPrivate, Changes: s.Changes, Layers: layers}
	s.Watch = &alerting.Watch{Repo: st, Sender: sender, Levels: d.Alerts.Levels, Location: d.Alerts.Location,
		KeyExpiryWarning: d.Alerts.KeyExpiryWarning, QuotaThreshold: d.Alerts.QuotaThreshold, Logger: d.Logger}
	s.Reports = &reports.Service{Repo: st, Operations: st, Directory: s.Members, Budgets: d.Tracker != nil, MCP: d.MCP != nil}
	if d.Tracker != nil {
		s.Budgets.Tracker, s.Watch.Tracker = d.Tracker, d.Tracker
	}
	return s
}

// commandLayers are the outermost layers of the writ commands: a trace
// and metrics when there are instruments, then a log line, at info level
// for the domain's refusals.
func commandLayers(d Deps) []writ.Layer {
	var layers []writ.Layer
	if d.Instruments != nil {
		layers = append(layers, otelwrit.Middleware(d.Instruments))
	}
	return append(layers, writ.Log(d.Logger, writ.RefusedWhen(changes.Refused)))
}

// Bind connects the services to the serving gateway, to the router it
// routes with and to quota, which reads quotas at once; quota may be nil.
func (s *Services) Bind(gw *gateway.Gateway, quota providers.QuotaReader) *Services {
	router := gw.Router()
	s.Members.Keys = gw
	s.Keys.Cache = gw
	s.Providers.Runtime, s.Providers.Quota = gw, quota
	s.Routes.Runtime = router
	s.Routes.QueueDepth = gw.QueueDepth
	s.Watch.Names = router
	s.Reports.Runtime = router
	return s
}

// Admin returns the services the admin API calls.
func (s *Services) Admin() admin.Services {
	return admin.Services{Gateways: s.Gateways, AppCommands: s.AppCommands, AppQueries: s.AppQueries, Keys: s.Keys, Members: s.Members,
		Providers: s.Providers, Routes: s.Routes, Budgets: s.Budgets, Alerts: s.Alerts, Safety: s.Safety, MCP: s.MCP, Reports: s.Reports}
}
