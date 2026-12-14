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
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/luminyra/memo"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/pricing"
	"github.com/luminyra/weir/internal/store"
)

// KeyPrefix is the prefix of weir's API keys.
const KeyPrefix = "weir"

// KeyStore reads keys by ID.
type KeyStore interface {
	Key(ctx context.Context, id string) (core.Key, error)
}

// Recorder takes usage records; it must not block.
type Recorder interface {
	Record(store.Usage)
}

// Disabler turns off a provider whose credential the upstream refused.
type Disabler interface {
	DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error)
}

// Budget reserves spending before a request and settles it after.
// *budget.Tracker implements it.
type Budget interface {
	Reserve(ctx context.Context, requestID string, budgets []budget.Budget, estimate toll.Amount) (*budget.Hold, error)
}

// Options configure a [Gateway].
type Options struct {
	Keys     KeyStore
	Prices   *pricing.Prices
	Recorder Recorder
	Disabler Disabler
	// Budget enforces spending limits; nil enforces none.
	Budget Budget
	// Metrics records request metrics; nil records none.
	Metrics *Metrics
	Logger  *slog.Logger
	Version string

	// MaxBodyBytes caps a request body. Zero means 32 MiB.
	MaxBodyBytes int64
	// MaxAttempts caps the targets one request tries. Zero means 3.
	MaxAttempts int
	// DefaultMaxTokens is the output limit for an upstream that requires
	// one, and for budget estimates, when a request sets none. Zero means
	// 8192.
	DefaultMaxTokens int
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
	// StickyTTL is how long a client stays on a target of a sticky route.
	// Zero means one hour.
	StickyTTL time.Duration
	// AllowDirect lets every key address a provider model directly as
	// "<provider>/<model>"; admin keys always may.
	AllowDirect bool
	// KeyCacheTTL is how long a key record is reused, which is how long a
	// revoked key keeps working. Zero means 30s.
	KeyCacheTTL time.Duration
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
	keys     *memo.Cache[string, *core.Key]
	verifier *seal.APIKeyVerifier
	health   *health
	sticky   *memo.Cache[string, string]
	retries  *resil.RetryBudget
	mux      *http.ServeMux

	limitMu  sync.Mutex
	limiters map[int]*resil.KeyedLimiter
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
	if o.OverloadCooldown == 0 {
		o.OverloadCooldown = 10 * time.Second
	}
	if o.RateLimitCooldown == 0 {
		o.RateLimitCooldown = 30 * time.Second
	}
	if o.MaxCooldown == 0 {
		o.MaxCooldown = 10 * time.Minute
	}
	if o.StickyTTL == 0 {
		o.StickyTTL = time.Hour
	}
	if o.KeyCacheTTL == 0 {
		o.KeyCacheTTL = 30 * time.Second
	}
	if o.Prices == nil {
		o.Prices = pricing.New()
	}
	g := &Gateway{o: o, limiters: map[int]*resil.KeyedLimiter{}}
	g.state.Store(st)
	var err error
	g.keys, err = memo.New(memo.Config[string, *core.Key]{
		Capacity: 10000, TTL: o.KeyCacheTTL, CacheMissing: true,
		Loader: func(ctx context.Context, ids []string) (map[string]*core.Key, error) {
			out := make(map[string]*core.Key, len(ids))
			for _, id := range ids {
				k, err := o.Keys.Key(ctx, id)
				if errors.Is(err, core.ErrNotFound) {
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
	if g.sticky, err = memo.New(memo.Config[string, string]{Capacity: 100000, TTL: o.StickyTTL}); err != nil {
		return nil, err
	}
	if g.retries, err = resil.NewRetryBudget(o.RetryBudget); err != nil {
		return nil, err
	}
	g.mux = http.NewServeMux()
	g.mux.HandleFunc("POST /v1/chat/completions", g.generate(clientOpenAI))
	g.mux.HandleFunc("POST /v1/responses", g.generate(clientResponses))
	g.mux.HandleFunc("POST /v1/messages", g.generate(clientAnthropic))
	g.mux.HandleFunc("POST /v1/messages/count_tokens", g.countTokens)
	g.mux.HandleFunc("POST /v1beta/models/{call}", g.gemini)
	g.mux.HandleFunc("GET /v1/models", g.models)
	g.mux.HandleFunc("GET /v1beta/models", g.models)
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
	keys *memo.Cache[string, *core.Key]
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
type Principal struct {
	Key    *core.Key
	Member core.Member
}

// IsAdmin reports whether the caller may use the admin API.
func (p *Principal) IsAdmin() bool { return p.Key.Admin && p.Member.Role == core.RoleAdmin }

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
	m, ok := g.State().Member(k.MemberID)
	if !ok || m.Disabled {
		return nil, seal.ErrUnauthenticated
	}
	return &Principal{Key: k, Member: m}, nil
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
func (g *Gateway) limit(ctx context.Context, k *core.Key) bool {
	rpm := k.RPM
	if rpm == 0 {
		rpm = g.o.DefaultRPM
	}
	if rpm <= 0 {
		return true
	}
	g.limitMu.Lock()
	l, ok := g.limiters[rpm]
	if !ok {
		var err error
		l, err = resil.NewKeyedLimiter(resil.LimiterConfig{Rate: float64(rpm), Per: time.Minute, Burst: max(rpm/6, 1)}, 100000)
		if err != nil {
			g.limitMu.Unlock()
			return true
		}
		g.limiters[rpm] = l
	}
	g.limitMu.Unlock()
	return l.Do(ctx, k.ID, func(context.Context) error { return nil }) == nil
}
