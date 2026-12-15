package providers

import (
	"context"
	"net/http"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Repository keeps providers and their credentials. *persistence.Store
// implements it.
type Repository interface {
	Provider(ctx context.Context, id uuid.UUID) (upstream.Provider, error)
	Providers(ctx context.Context) ([]upstream.Provider, error)
	ProvidersPage(ctx context.Context, q page.Query) (page.Page[upstream.Provider], error)
	CreateProvider(ctx context.Context, p *upstream.Provider) error
	UpdateProvider(ctx context.Context, p *upstream.Provider) error
	DeleteProvider(ctx context.Context, id uuid.UUID) error
	// DisableProvider and EnableProvider report whether they changed the
	// provider.
	DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error)
	EnableProvider(ctx context.Context, id uuid.UUID) (bool, error)

	CreateCredential(ctx context.Context, c *upstream.Credential) error
	UpdateCredential(ctx context.Context, c *upstream.Credential) error
	DeleteCredential(ctx context.Context, id uuid.UUID) error
	// DisableCredential and EnableCredential report whether they changed
	// the credential.
	DisableCredential(ctx context.Context, id uuid.UUID, reason string) (bool, error)
	EnableCredential(ctx context.Context, id uuid.UUID) (bool, error)

	Tx(ctx context.Context, fn func(context.Context) error) error
}

// Endpoints resolves the endpoints of providers and lists the built-in
// presets. provider.Resolver implements it.
type Endpoints interface {
	// Endpoints returns the base URL of each of p's endpoints by dialect,
	// or why p's endpoints are not valid.
	Endpoints(p *upstream.Provider) (map[string]string, error)
	Presets() []upstream.Preset
}

// Runtime is what the serving gateway knows of providers.
// *gateway.Gateway implements it.
type Runtime interface {
	// Probe sends a test request for model to p's endpoints; client nil
	// uses the provider's client.
	Probe(ctx context.Context, p upstream.Provider, credential, dialect, model string, client *http.Client) ([]ProbeResult, error)
	// Quotas lists the quotas of the named provider's credentials, or of
	// every provider with a quota source when name is empty.
	Quotas(name string) []QuotaStatus
}

// QuotaReader reads a provider's quotas at once. *inference.QuotaPoller
// implements it.
type QuotaReader interface {
	ReadProvider(ctx context.Context, provider string) []upstream.Quota
}

// Alerts queues alerts. *alerting.Sender implements it.
type Alerts interface {
	Emit(ctx context.Context, e alert.Event)
}

// Changes records and spreads a change. *changes.Service implements it.
type Changes interface {
	Record(ctx context.Context, actor access.Actor, action, resource, id string, detail map[string]any)
	Spread(ctx context.Context) error
}

// Patch is a partial change from a request.
type Patch interface {
	// Fields reports the top-level fields the change sets.
	Fields() (map[string]bool, error)
	// Apply sets those fields on v.
	Apply(v any) error
}
