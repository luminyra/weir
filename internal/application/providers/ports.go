package providers

import (
	"context"
	"net/http"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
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
	// RenameTargets points the route targets that name the provider old
	// at the provider new, and reports how many routes it changed.
	RenameTargets(ctx context.Context, old, new string) (int, error)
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

	Proxies(ctx context.Context) ([]upstream.Proxy, error)
	Proxy(ctx context.Context, id uuid.UUID) (upstream.Proxy, error)
	CreateProxy(ctx context.Context, p *upstream.Proxy) error
	UpdateProxy(ctx context.Context, p *upstream.Proxy) error
	// DeleteProxy refuses a proxy a provider uses.
	DeleteProxy(ctx context.Context, id uuid.UUID) error
	// RecordProxyCheck records a test of a proxy and moves it up or down
	// by [upstream.Proxy.Observe], atomically, returning the proxy after
	// the test and how it moved.
	RecordProxyCheck(ctx context.Context, id uuid.UUID, c upstream.ProxyCheck) (upstream.Proxy, upstream.ProxyMove, error)
	// ProxyUsers names the providers that use a proxy.
	ProxyUsers(ctx context.Context, id uuid.UUID) ([]string, error)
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
	// SpendStatus says what a credential with a spend cap spent in its
	// window and, while the cap holds, until when; ok is false before
	// it was summed.
	SpendStatus(c upstream.Credential) (spent toll.Amount, until time.Time, ok bool)
	// ListModels asks p's upstream for its models with a credential, by
	// ID or label or the first enabled one when empty; client nil uses
	// the provider's client.
	ListModels(ctx context.Context, p upstream.Provider, credential string, client *http.Client) ([]string, error)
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

// Changes commits and spreads changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
	// Spread tells every instance to reload, after a change weir made by
	// itself.
	Spread(ctx context.Context) error
}

// Patch is a partial change from a request.
type Patch interface {
	// Fields reports the top-level fields the change sets.
	Fields() (map[string]bool, error)
	// Apply sets those fields on v.
	Apply(v any) error
}
