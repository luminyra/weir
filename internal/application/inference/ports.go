package inference

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Resolver resolves a provider's endpoints from its preset and its own
// settings.
type Resolver interface {
	Endpoints(p *upstream.Provider) (map[string]upstream.Endpoint, error)
}

// Wire reaches providers: it resolves their endpoints, builds the URL and
// body of each operation, sets credentials and reads event streams.
// *provider.Wire implements it.
type Wire interface {
	Resolver
	// URL returns the URL of an operation at an endpoint, or "" when the
	// endpoint cannot do it.
	URL(e upstream.Endpoint, op upstream.Op, model string, stream bool) string
	// Shape adapts a request body in the endpoint's dialect to its
	// platform; beta is the client's Anthropic-Beta header.
	Shape(e upstream.Endpoint, op upstream.Op, body []byte, beta []string) ([]byte, error)
	// Authorize sets the credential of a request whose body is final,
	// signing it at now where the platform signs. client is the
	// provider's. A credential that cannot be used fails with an
	// *upstream.CredentialError.
	Authorize(ctx context.Context, req *http.Request, client *http.Client, e upstream.Endpoint, credential string, body []byte, now time.Time) error
	// Events returns a streamed response body as server-sent events.
	Events(e upstream.Endpoint, body io.ReadCloser) io.ReadCloser
}

// Prices finds the price of a model. *pricing.Prices implements it.
type Prices interface {
	// Resolve returns the price of an upstream model of a provider
	// preset at a time; fallback reports the configured fallback price,
	// and found is false when nothing prices the model.
	Resolve(model, preset string, at time.Time) (price toll.Price, found, fallback bool)
}

// Catalog is the synced model metadata. *catalog.Catalog implements it.
type Catalog interface {
	Lookup(model string) (routes.ModelInfo, bool)
}

// QuotaReader reads what providers' credentials have left.
// quota.Reader implements it.
type QuotaReader interface {
	// Source returns a provider's quota source and the URL to read it
	// from; ok is false for a provider without one.
	Source(p *upstream.Provider, endpoints map[string]upstream.Endpoint) (src upstream.QuotaSource, url string, ok bool)
	// Read reads one credential's quota with the provider's client.
	Read(ctx context.Context, client *http.Client, src upstream.QuotaSource, url string, auth upstream.QuotaAuth, now time.Time) (upstream.Quota, error)
}

// AffinityStore shares which target last served each session of an
// auto sticky route with other instances.
type AffinityStore interface {
	SaveAffinity(ctx context.Context, key, target string, until time.Time) error
	Affinity(ctx context.Context, key string) (target string, until time.Time, ok bool, err error)
}

// noPrices prices nothing.
type noPrices struct{}

func (noPrices) Resolve(string, string, time.Time) (toll.Price, bool, bool) {
	return toll.Price{}, false, false
}
