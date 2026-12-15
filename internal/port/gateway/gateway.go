// Package gateway serves the model APIs that clients call: OpenAI Chat
// Completions and Responses, Anthropic Messages and Gemini
// generateContent. It authenticates the caller's key, resolves the model
// to a route, reserves budget, picks a target, translates the request with
// loom, fails over before the first response byte, and records usage and
// cost.
package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/lane"
	"github.com/luminyra/memo"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/application/inference"
	"go.opentelemetry.io/otel/trace"
)

// KeyPrefix is the prefix of weir's API keys.
const KeyPrefix = "weir"

// KeyStore reads keys by ID.
type KeyStore interface {
	inference.Reader
	Key(ctx context.Context, id string) (access.Key, error)
}

// Recorder takes usage records; it must not block.
type Recorder = inference.Recorder

// Disabler turns off a credential the upstream refused, or a provider
// without credentials whose requests it refused.
type Disabler interface {
	DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error)
	DisableCredential(ctx context.Context, provider, id uuid.UUID, reason string) (bool, error)
}

// Budget reserves spending before a request and settles it after.
// *budget.Tracker implements it.
type Budget = inference.Budget

// Options configure a [Gateway].
type Options struct {
	Keys     KeyStore
	Prices   *pricing.Prices
	Recorder Recorder
	Disabler Disabler
	// Budget enforces spending limits; nil enforces none.
	Budget Budget
	// OnSpend, when set, is called in its own goroutine after a request's
	// cost is charged to budgets, such as to check alert thresholds.
	OnSpend func(ctx context.Context, budgets []budget.Budget)
	// Metrics records request metrics; nil records none.
	Metrics *Metrics
	// TracerProvider records a span per request and per upstream attempt,
	// and per probe and quota read; nil records none.
	TracerProvider trace.TracerProvider
	Logger         *slog.Logger
	Version        string

	// MaxBodyBytes caps a request body. Zero means 32 MiB.
	MaxBodyBytes int64
	// MaxAttempts caps the targets one request tries. Zero means 3.
	MaxAttempts int
	// DefaultMaxTokens is the output limit for an upstream that requires
	// one when a request sets none and the model's output limit is
	// unknown, and the output of budget estimates. Zero means 8192.
	DefaultMaxTokens int
	// MaxOutputTokens caps the output limit weir asks for on a request's
	// behalf: a model's known output limit, when the request sets none
	// and the upstream requires one. Zero means 32768.
	MaxOutputTokens int
	// Catalog holds the synced model metadata, whose context windows and
	// output limits apply where the admin set none; nil knows none.
	Catalog *catalog.Catalog
	// DefaultRPM caps each key's requests per minute when the key sets no
	// limit. Zero means no limit.
	DefaultRPM int
	// OverloadCooldown keeps an overloaded target out. Zero means 10s.
	OverloadCooldown time.Duration
	// RateLimitCooldown keeps a rate-limited target out when the upstream
	// does not say for how long. Zero means 30s.
	RateLimitCooldown time.Duration
	// MaxCooldown caps a cooldown that an upstream asks for. Zero means
	// 10 minutes.
	MaxCooldown time.Duration
	// Cooldowns shares the targets cooling down with other instances; nil
	// keeps them in this process.
	Cooldowns CooldownStore
	// Counters shares the keys' request rate counts with other instances;
	// nil counts in this process alone.
	Counters resil.CounterStore
	// AllowDirect lets every key address a provider model directly as
	// "<provider>/<model>"; admin keys always may.
	AllowDirect bool
	// KeyCacheTTL is how long a key record is reused, which is how long a
	// revoked key keeps working. Zero means 30s.
	KeyCacheTTL time.Duration
	// CacheTTL is how long an auto sticky route keeps a session on the
	// target that last served it, the time a prompt cache stays warm;
	// a request with a 1h cache breakpoint keeps it an hour. Zero means
	// 5 minutes.
	CacheTTL time.Duration
	// MaxSessions bounds the sessions of auto sticky routes remembered in
	// this process. Zero means 100000.
	MaxSessions int
	// Sessions shares the sessions of auto sticky routes with other
	// instances; nil keeps them in this process.
	Sessions AffinityStore
	// Outlier ejects failing providers.
	Outlier resil.OutlierConfig[string]
	// RetryBudget bounds failover attempts.
	RetryBudget resil.RetryBudgetConfig

	now func() time.Time
	rnd func(int) int
}

// Gateway serves the model APIs. It is an http.Handler.
type Gateway struct {
	o        Options
	state    atomic.Pointer[State]
	keys     *memo.Cache[string, *access.Key]
	verifier *seal.APIKeyVerifier
	health   *health
	affinity *affinity
	tokens   tokens
	retries  *resil.RetryBudget
	fwd      *lane.Forwarder
	mux      *http.ServeMux
	tracer   trace.Tracer

	limitMu  sync.Mutex
	limiters map[int]*keyLimiter
}

// CooldownStore records a target's cooldown for every instance.
type CooldownStore interface {
	SetCooldown(ctx context.Context, c upstream.Cooldown) error
}

// keyLimiter caps the keys of one requests-per-minute value: a local
// limiter turns away what this instance alone sees too much of, and the
// shared one counts across instances.
type keyLimiter struct {
	local  *resil.KeyedLimiter
	shared *resil.SharedLimiter
}

// New returns a gateway serving st.
func New(st *State, o Options) (*Gateway, error) {
	if o.now == nil {
		o.now = time.Now
	}
	if o.rnd == nil {
		o.rnd = randN
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.MaxBodyBytes == 0 {
		o.MaxBodyBytes = 32 << 20
	}
	if o.MaxAttempts == 0 {
		o.MaxAttempts = 3
	}
	if o.DefaultMaxTokens == 0 {
		o.DefaultMaxTokens = 8192
	}
	if o.MaxOutputTokens == 0 {
		o.MaxOutputTokens = 32768
	}
	if o.OverloadCooldown == 0 {
		o.OverloadCooldown = 10 * time.Second
	}
	if o.RateLimitCooldown == 0 {
		o.RateLimitCooldown = 30 * time.Second
	}
	if o.MaxCooldown == 0 {
		o.MaxCooldown = 10 * time.Minute
	}
	if o.CacheTTL == 0 {
		o.CacheTTL = defaultCacheTTL
	}
	if o.KeyCacheTTL == 0 {
		o.KeyCacheTTL = 30 * time.Second
	}
	if o.Prices == nil {
		o.Prices = pricing.New()
	}
	g := &Gateway{o: o, limiters: map[int]*keyLimiter{}, affinity: newAffinity(o.MaxSessions, o.Sessions, o.Logger),
		tracer: tracerOf(o.TracerProvider)}
	g.state.Store(st)
	var err error
	g.keys, err = memo.New(memo.Config[string, *access.Key]{
		Capacity: 10000, TTL: o.KeyCacheTTL, CacheMissing: true,
		Loader: func(ctx context.Context, ids []string) (map[string]*access.Key, error) {
			out := make(map[string]*access.Key, len(ids))
			for _, id := range ids {
				k, err := o.Keys.Key(ctx, id)
				if errors.Is(err, domain.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, err
				}
				out[id] = &k
			}
			return out, nil
		},
	})
	if err != nil {
		return nil, err
	}
	g.verifier, err = seal.NewAPIKeyVerifier(seal.APIKeyConfig{
		Prefix: KeyPrefix, CacheTTL: -1, Store: sealStore{g.keys}, Now: o.now,
	})
	if err != nil {
		return nil, err
	}
	if g.health, err = newHealth(o.Outlier, o.now); err != nil {
		return nil, err
	}
	if err := o.Metrics.observe(g); err != nil {
		return nil, err
	}
	if g.retries, err = resil.NewRetryBudget(o.RetryBudget); err != nil {
		return nil, err
	}
	// Each request fails over to other targets for as long as nothing has
	// reached the client, within the attempts and the retry budget.
	g.fwd = &lane.Forwarder{Attempts: o.MaxAttempts, Budget: g.retries, ErrorBodyBytes: maxErrorBody}
	g.mux = http.NewServeMux()
	for pattern, h := range map[string]http.HandlerFunc{
		"POST /v1/chat/completions":       g.generate(clientOpenAI),
		"POST /v1/responses":              g.generate(clientResponses),
		"POST /v1/messages":               g.generate(clientAnthropic),
		"POST /v1/messages/count_tokens":  g.counter(clientAnthropic),
		"POST /v1/responses/input_tokens": g.counter(clientResponses),
		"POST /v1beta/models/{call}":      g.gemini,
		"POST /v1/embeddings":             g.pass(embeddingsAPI),
		"POST /v1/rerank":                 g.pass(rerankAPI),
		"GET /v1/models":                  g.models,
		"GET /v1beta/models":              g.models,
	} {
		// The server span and its metrics take the pattern's route.
		g.mux.HandleFunc(pattern, route(pattern, h))
	}
	return g, nil
}

// ServeHTTP serves the model APIs.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) { g.mux.ServeHTTP(w, r) }

// Apply switches to a new snapshot. Requests in flight keep the old one.
func (g *Gateway) Apply(st *State) {
	g.state.Store(st)
	g.health.reset()
}

// State returns the current snapshot.
func (g *Gateway) State() *State { return g.state.Load() }

// ForgetKey drops a cached key record, after it changed.
func (g *Gateway) ForgetKey(id string) { g.keys.Delete(id) }

// ForgetKeys drops every cached key record.
func (g *Gateway) ForgetKeys() { g.keys.Purge() }

// sealStore serves seal's key lookups from the gateway's key cache, so a
// key is read from the database once per KeyCacheTTL for both.
type sealStore struct {
	keys *memo.Cache[string, *access.Key]
}

func (s sealStore) APIKey(ctx context.Context, id string) (*seal.APIKey, error) {
	k, found, err := s.keys.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found || k.RevokedAt != nil {
		return nil, seal.ErrUnauthenticated
	}
	rec := &seal.APIKey{ID: k.ID, Hash: k.Hash, Subject: k.MemberID.String()}
	if k.ProjectID != nil {
		rec.Tenant = k.ProjectID.String()
	}
	if k.ExpiresAt != nil {
		rec.ExpiresAt = *k.ExpiresAt
	}
	return rec, nil
}

// Principal is an authenticated caller.
type Principal = inference.Principal

// ErrUnavailable reports that keys cannot be checked because the database
// does not answer.
var ErrUnavailable = errors.New("key store unavailable")

// Authenticate checks the request's key: a Bearer token, an x-api-key or
// x-goog-api-key header, or a key query parameter. It returns
// seal.ErrUnauthenticated for a missing, unknown, expired or revoked key
// or a disabled member, and [ErrUnavailable] when keys cannot be read.
func (g *Gateway) Authenticate(r *http.Request) (*Principal, error) {
	raw := requestKey(r)
	if raw == "" {
		return nil, seal.ErrUnauthenticated
	}
	ctx := r.Context()
	claims, err := g.verifier.Verify(ctx, raw)
	if errors.Is(err, seal.ErrKeysUnavailable) {
		return nil, ErrUnavailable
	}
	if err != nil {
		return nil, seal.ErrUnauthenticated
	}
	k, found, err := g.keys.Get(ctx, claims.ID)
	if err != nil {
		return nil, ErrUnavailable
	}
	if !found || !k.Usable(g.o.now()) {
		return nil, seal.ErrUnauthenticated
	}
	p, err := inference.Admit(ctx, g.o.Keys, k, g.o.now())
	if errors.Is(err, domain.ErrNotFound) {
		return nil, seal.ErrUnauthenticated
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	return p, nil
}
func requestKey(r *http.Request) string {
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(v)
	}
	for _, h := range []string{"X-Api-Key", "X-Goog-Api-Key"} {
		if v := r.Header.Get(h); v != "" {
			return strings.TrimSpace(v)
		}
	}
	return r.URL.Query().Get("key")
}

// limit admits a request of the key under its requests-per-minute cap.
func (g *Gateway) limit(ctx context.Context, k *access.Key) bool {
	rpm := k.RPM
	if rpm == 0 {
		rpm = g.o.DefaultRPM
	}
	if rpm <= 0 {
		return true
	}
	l, err := g.limiter(rpm)
	if err != nil {
		g.o.Logger.ErrorContext(ctx, "cannot build a rate limiter", slog.Int("rpm", rpm), slog.Any("error", err))
		return true
	}
	if l.local.Do(ctx, k.ID, func(context.Context) error { return nil }) != nil {
		return false
	}
	return l.shared == nil || l.shared.Allow(ctx, k.ID)
}

func (g *Gateway) limiter(rpm int) (*keyLimiter, error) {
	g.limitMu.Lock()
	defer g.limitMu.Unlock()
	if l, ok := g.limiters[rpm]; ok {
		return l, nil
	}
	local, err := resil.NewKeyedLimiter(resil.LimiterConfig{Rate: float64(rpm), Per: time.Minute, Burst: max(rpm/6, 1)}, 100000)
	if err != nil {
		return nil, err
	}
	l := &keyLimiter{local: local}
	if g.o.Counters != nil {
		// A batch of a thirtieth of the limit saves round trips while
		// keeping what instances hold back small.
		l.shared, err = resil.NewSharedLimiter(g.o.Counters, "weir_rpm_"+strconv.Itoa(rpm), resil.SharedLimiterConfig{
			Limit: rpm, Window: time.Minute, Batch: min(max(rpm/30, 1), 20),
			OnStoreError: func(err error) { g.o.Logger.Warn("shared rate limit store failed", slog.Any("error", err)) },
		})
		if err != nil {
			return nil, err
		}
	}
	g.limiters[rpm] = l
	return l, nil
}

// ApplyCooldowns takes cooldowns other instances recorded. A cooldown that
// ends sooner than the one in place changes nothing.
func (g *Gateway) ApplyCooldowns(cs ...upstream.Cooldown) {
	for _, c := range cs {
		if c.Clear {
			g.health.clear(c.Target)
			continue
		}
		g.health.cool(c.Target, c.Until, c.RateLimit)
	}
}
