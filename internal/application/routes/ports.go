package routes

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Repository keeps routes, model settings and the synced catalogs, and
// reads the providers routes target. *persistence.Store implements it.
type Repository interface {
	Route(ctx context.Context, id uuid.UUID) (routing.Route, error)
	Routes(ctx context.Context) ([]routing.Route, error)
	RoutesPage(ctx context.Context, q page.Query) (page.Page[routing.Route], error)
	CreateRoute(ctx context.Context, r *routing.Route) error
	UpdateRoute(ctx context.Context, r *routing.Route) error
	DeleteRoute(ctx context.Context, id uuid.UUID) error

	Providers(ctx context.Context) ([]upstream.Provider, error)

	Model(ctx context.Context, name string) (routing.Model, error)
	Models(ctx context.Context) ([]routing.Model, error)
	ModelsPage(ctx context.Context, q page.Query) (page.Page[routing.Model], error)
	PutModel(ctx context.Context, m *routing.Model) error
	DeleteModel(ctx context.Context, name string) error

	CatalogSources(ctx context.Context) ([]CatalogSource, error)
}

// Endpoints resolves the endpoints of providers. provider.Resolver
// implements it.
type Endpoints interface {
	// Endpoints returns the base URL of each of p's endpoints by dialect.
	Endpoints(p *upstream.Provider) (map[string]string, error)
}

// Runtime is what the serving gateway knows of routes.
// *inference.Router implements it.
type Runtime interface {
	// RouteStatus returns the status of each target of a route by name,
	// false when the gateway serves no such route.
	RouteStatus(name string) ([]TargetStatus, bool)
	// Unpriced lists the served targets whose models have no price at t.
	Unpriced(t time.Time) []UnpricedTarget
}

// Catalog is the synced model metadata in memory. *catalog.Catalog
// implements it.
type Catalog interface {
	Lookup(model string) (ModelInfo, bool)
	Len() int
}

// Prices prices models. *pricing.Prices implements it.
type Prices interface {
	Lookup(model, preset string, at time.Time) (toll.Price, bool)
	// Find is Lookup that names the source of the price: PriceCustom,
	// PriceCatalogFile, PriceSynced, PricePreset or PriceLiteLLM.
	Find(model, preset string, at time.Time) (toll.Price, string, bool)
}

// The sources of a price, from the first weir asks to the last.
const (
	PriceCustom      = "custom"       // set by an admin, kept in the database
	PriceCatalogFile = "catalog_file" // pricing.catalog_file
	PriceSynced      = "synced"       // the synced LiteLLM price list
	PricePreset      = "preset"       // the built-in model presets
	PriceLiteLLM     = "litellm_file" // pricing.litellm_file
)

// Presets are the built-in models of the provider presets.
// *presets.Catalog implements it.
type Presets interface {
	Models() []PresetModel
}

// Syncer syncs the public model catalogs. *catalog.Syncer implements it.
type Syncer interface {
	// Sync syncs each source that is due, or every one when force is set.
	Sync(ctx context.Context, force bool) ([]SyncReport, error)
}

// Alerts queues alerts. *alerting.Sender implements it.
type Alerts interface {
	Emit(ctx context.Context, e alert.Event)
}

// Changes commits, records and spreads changes. *changes.Service
// implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
	// Record audits a catalog sync an admin asked for, after it ran.
	Record(ctx context.Context, actor access.Actor, action, resource, id string, detail map[string]any)
	// Spread tells every instance to reload.
	Spread(ctx context.Context) error
}

// Patch is a partial change from a request.
type Patch interface {
	// Fields reports the top-level fields the change sets.
	Fields() (map[string]bool, error)
	// Apply sets those fields on v.
	Apply(v any) error
}
