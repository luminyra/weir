// Package gateway serves the model APIs that clients call: OpenAI Chat
// Completions and Responses, Anthropic Messages and Gemini
// generateContent, and passes OpenAI embeddings, rerank, decisions and
// the audio and image APIs through. It also offers the tools of MCP
// servers. It authenticates the caller's key, resolves the model
// to a route, reserves budget, picks a target, translates the request with
// loom, fails over before the first response byte, and records usage and
// cost.
package gateway

import (
	"container/list"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/lane"
	"github.com/luminyra/memo"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"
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
	Keys KeyStore
	// ClaudeToken and ChatGPTToken read the current access token of a
	// member's linked account, refreshing it when needed. Without one, its
	// paths are off.
	ClaudeToken  func(ctx context.Context, credential, owner uuid.UUID) (string, error)
	ChatGPTToken func(ctx context.Context, credential, owner uuid.UUID) (string, error)
	// SharedToken reads the current grant of a shared OAuth credential,
	// such as a Grok subscription's, refreshing it through the provider's
	// client when needed. Without it such credentials cannot be used.
	SharedToken func(ctx context.Context, credential uuid.UUID, client *http.Client) (upstream.OAuthGrant, error)
	// Wire reaches the providers; it is required.
	Wire     inference.Wire
	Recorder Recorder
	// Ledger stores the usage of applications that charge for it before
	// their answers end.
	Ledger inference.Ledger
	// LingerTimeout is how long weir reads on for the usage of an answer
	// whose client left, when the application charges for its usage. Zero
	// ends the answer with its client. LingerLimit caps the answers read
	// on at once for one application, and LingerLimitPerUser those of one
	// of its end users, or of a key when a request names none. Zero means
	// 100 and 5.
	LingerTimeout      time.Duration
	LingerLimit        int
	LingerLimitPerUser int
	// UnseenRate is how many tokens a second a model whose speed weir has
	// not measured is taken to reason at, when an answer of such an
	// application has to be estimated, and UnseenLimit the most tokens one
	// estimate adds for that; zero adds none.
	UnseenRate, UnseenLimit int
	Disabler                Disabler
	// SaveQuota records, for every instance, the plan quota a linked
	// credential's answers carry in their headers; nil keeps it here.
	SaveQuota func(ctx context.Context, q upstream.Quota) error
	// QuotaRead is called, at most once a minute an account, with a plan
	// quota answers carried, as the quota poller calls it after a read,
	// such as to alert.
	QuotaRead func(ctx context.Context, src upstream.QuotaSource, prev, cur upstream.Quota)
	// OutOfCredit, when set, is called in its own goroutine when a vendor
	// answers 402 for a model with a credential, such as to alert.
	OutOfCredit func(ctx context.Context, provider, credential, model, reason string)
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
	// Moderator checks the requests under a content policy that asks for
	// moderation; nil fails each such check. ModerationFailOpen lets a
	// request pass when the check fails, instead of refusing it.
	Moderator          Moderator
	ModerationFailOpen bool
	// MCP serves the tools of MCP servers at /mcp; nil serves none.
	MCP     *MCPOptions
	Version string

	// MaxBodyBytes caps a request body. Zero means 32 MiB.
	MaxBodyBytes int64
	// MaxAttempts caps the targets one request tries. Zero means 3.
	MaxAttempts int
	// DefaultMaxTokens is the output limit for an upstream that requires
	// one when a request sets none and the model's output limit is
	// unknown, and the output a budget reserves then. Zero means 8192.
	DefaultMaxTokens int
	// MaxOutputTokens caps the output limit weir asks for on a request's
	// behalf: a model's known output limit, when the request sets none
	// and the upstream requires one or a budget applies. Zero means 32768.
	MaxOutputTokens int
	// HostedTools are the types of hosted tools that clients may use though
	// weir cannot price them, such as image_generation. A key under a
	// spending limit and an application that charges for its usage may not.
	HostedTools []string
	// DefaultRPM caps each key's requests per minute when the key sets no
	// limit. Zero means no limit.
	DefaultRPM int
	// DefaultTPM caps each key's tokens per minute when the key sets no
	// limit. Zero means no limit.
	DefaultTPM int
	// AutoCache marks prompt cache breakpoints on Anthropic requests that
	// have none, unless a rewrite rule turns it off.
	AutoCache         bool
	StreamIdleTimeout time.Duration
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
	// CredentialSlots enforces configured credential concurrency across instances.
	CredentialSlots CredentialSlots
	// CredentialPacer spaces the calls on credentials with a minimum
	// interval across instances; nil paces in this process alone.
	CredentialPacer CredentialPacer
	CallerSlots     CallerSlots
	// Counters shares the keys' request and token rate counts with other
	// instances; nil counts in this process alone.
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
	// RetryBudget bounds failover attempts.
	RetryBudget resil.RetryBudgetConfig
	// LimiterConfig, when set, adjusts each shared rate limiter's
	// configuration, such as otelresil's Metrics.SharedLimiterConfig
	// counting store errors.
	LimiterConfig func(name string, cfg resil.SharedLimiterConfig) resil.SharedLimiterConfig

	now func() time.Time
	rnd func(int) int
}

// Gateway serves the model APIs. It is an http.Handler.
type Gateway struct {
	o        Options
	router   *inference.Router
	health   *inference.Health
	observer planObserver
	keys     *memo.Cache[string, *access.Key]
	verifier *seal.APIKeyVerifier
	retries  *resil.RetryBudget
	fwd      *lane.Forwarder
	mux      *http.ServeMux
	tracer   trace.Tracer
	tokens   *tokenLimits
	queues   routeQueues
	pacer    CredentialPacer
	shared   sharedTokens
	linger   *lingering
	refused  throttle
	mcp      *mcpGateway

	limitMu    sync.Mutex
	limiters   map[string]*list.Element
	limitOrder list.List
	limitWarn  time.Time
}

// CooldownStore records a target's cooldown for every instance.
type CooldownStore interface {
	SetCooldown(ctx context.Context, c upstream.Cooldown) error
}

const maxLimiterKeys = 100000
const limiterIdle = 5 * time.Minute

type keyLimiter struct {
	id     string
	rpm    int
	used   time.Time
	local  *resil.Limiter
	shared *resil.SharedLimiter
}

// KeyCache returns the cache of key records, for its statistics.
func (g *Gateway) KeyCache() *memo.Cache[string, *access.Key] { return g.keys }

// New returns a gateway that routes with r.
func New(r *inference.Router, o Options) (*Gateway, error) {
	if r == nil || o.Wire == nil {
		return nil, errors.New("gateway: a router and Options.Wire are required")
	}
	if o.now == nil {
		o.now = time.Now
	}
	if o.rnd == nil {
		o.rnd = inference.RandN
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
	g := &Gateway{o: o, router: r, health: r.Health(), limiters: map[string]*list.Element{}, tracer: tracerOf(o.TracerProvider),
		tokens: newTokenLimits(o.Counters), pacer: o.CredentialPacer, linger: newLingering()}
	if g.pacer == nil {
		g.pacer = &localPacer{}
	}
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
	if err := o.Metrics.observe(g); err != nil {
		return nil, err
	}
	if g.retries, err = resil.NewRetryBudget(o.RetryBudget); err != nil {
		return nil, err
	}
	// Each request fails over to other targets for as long as nothing has
	// reached the client, within the attempts and the retry budget.
	if o.StreamIdleTimeout <= 0 {
		g.o.StreamIdleTimeout = 3 * time.Minute
	}
	g.fwd = &lane.Forwarder{IdleTimeout: g.o.StreamIdleTimeout, Attempts: o.MaxAttempts, Budget: g.retries, ErrorBodyBytes: maxErrorBody}
	g.mux = http.NewServeMux()
	for pattern, h := range map[string]http.HandlerFunc{
		"POST /v1/chat/completions":       g.generate(clientOpenAI, &poolMode),
		"POST /v1/responses":              g.generate(clientResponses, &poolMode),
		"POST " + codexResponsesPath:      g.generate(clientResponses, &codexMode),
		"POST " + claudeMessagesPath:      g.generate(clientAnthropic, &claudeMode),
		"GET " + claudeModelsPath:         g.models(clientAnthropic, &claudeMode),
		"POST " + chatGPTResponsesPath:    g.generate(clientResponses, &chatGPTMode),
		"GET " + chatGPTModelsPath:        g.models(clientOpenAI, &chatGPTMode),
		"GET " + codexModelsPath:          g.codexModels,
		"POST /v1/messages":               g.generate(clientAnthropic, &poolMode),
		"POST /v1/messages/count_tokens":  g.counter(clientAnthropic),
		"POST /v1/responses/input_tokens": g.counter(clientResponses),
		"POST /v1beta/models/{call}":      g.gemini,
		"POST /v1/embeddings":             g.pass(embeddingsAPI),
		"POST /v1/rerank":                 g.pass(rerankAPI),
		"POST /v1/decisions":              g.pass(decisionsAPI),
		"POST /v1/audio/transcriptions":   g.transcribe(transcriptionsAPI),
		"POST /v1/audio/translations":     g.transcribe(translationsAPI),
		"POST /v1/audio/speech":           g.speech,
		"POST /v1/images/generations":     g.image(false),
		"POST /v1/images/edits":           g.image(true),
		"GET /v1/models":                  g.models(clientOpenAI, &poolMode),
		"GET /v1beta/models":              g.models(clientGemini, &poolMode),
	} {
		// The server span and its metrics take the pattern's route.
		g.mux.HandleFunc(pattern, route(pattern, h))
	}
	if o.MCP != nil {
		g.mcp = &mcpGateway{g: g, o: *o.MCP}
		for _, method := range []string{"POST", "GET", "DELETE"} {
			g.mux.HandleFunc(method+" /mcp", route(method+" /mcp", g.mcp.serve))
		}
	}
	return g, nil
}

// ServeHTTP serves the model APIs.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) { g.mux.ServeHTTP(w, r) }

// Router returns the router the gateway routes with.
func (g *Gateway) Router() *inference.Router { return g.router }

// Apply switches its router to a new snapshot. Requests in flight keep
// the old one.
func (g *Gateway) Apply(st *inference.State) { g.router.Apply(st) }

// State returns its router's current snapshot.
func (g *Gateway) State() *inference.State { return g.router.State() }

// ApplyCooldowns takes cooldowns other instances recorded; see
// [inference.Router.ApplyCooldowns].
func (g *Gateway) ApplyCooldowns(cs ...upstream.Cooldown) { g.router.ApplyCooldowns(cs...) }

// ApplyQuotas takes quotas read by this or another instance.
func (g *Gateway) ApplyQuotas(qs ...upstream.Quota) { g.router.ApplyQuotas(qs...) }

// Quotas lists the quotas of the providers that have a quota source, or
// of the one named; see [inference.Router.Quotas].
func (g *Gateway) Quotas(name string) []inference.QuotaStatus { return g.router.Quotas(name) }

// SpendStatus says what a credential with a spend cap spent in its
// window, as this instance last summed it, and until when its cap holds.
func (g *Gateway) SpendStatus(c upstream.Credential) (toll.Amount, time.Time, bool) {
	return g.router.SpendStatus(c)
}

// RouteStatus returns the status of each target and credential of a
// route; see [inference.Router.RouteStatus].
func (g *Gateway) RouteStatus(name string) ([]inference.TargetStatus, bool) {
	return g.router.RouteStatus(name)
}

// Unpriced lists the targets of the served routes whose models no price
// source prices, at t.
func (g *Gateway) Unpriced(t time.Time) []inference.UnpricedTarget { return g.router.Unpriced(t) }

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
var ErrUnavailable = inference.ErrUnavailable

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
	if isCodex(r) {
		if keys := r.Header.Values("X-Weir-Key"); len(keys) == 1 {
			return strings.TrimSpace(keys[0])
		}
		return ""
	}
	if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(v)
	}
	for _, h := range []string{"X-Api-Key", "X-Goog-Api-Key"} {
		if v := r.Header.Get(h); v != "" {
			return strings.TrimSpace(v)
		}
	}
	// Only Gemini's API puts the key in the URL, where proxies and access
	// logs record it.
	if strings.HasPrefix(r.URL.Path, "/v1beta/") {
		return r.URL.Query().Get("key")
	}
	return ""
}

// limit admits a request of the key under its requests-per-minute cap.
func (g *Gateway) limit(ctx context.Context, k *access.Key) bool {
	rpm := k.RPM
	if rpm == 0 {
		rpm = g.o.DefaultRPM
	}
	return g.admit(ctx, k.ID, rpm)
}

// admit admits one more use of id under a cap of rpm a minute; zero is no
// cap.
func (g *Gateway) admit(ctx context.Context, id string, rpm int) bool {
	if rpm <= 0 {
		return true
	}
	l, err := g.limiter(id, rpm)
	if err != nil {
		g.warnLimiter(err)
		return false
	}
	if l.local.Do(ctx, func(context.Context) error { return nil }) != nil {
		return false
	}
	return l.shared == nil || l.shared.Allow(ctx, id)
}

func (g *Gateway) warnLimiter(err error) {
	g.limitMu.Lock()
	now := g.o.now()
	warn := !now.Before(g.limitWarn)
	if warn {
		g.limitWarn = now.Add(time.Minute)
	}
	g.limitMu.Unlock()
	if warn {
		g.o.Logger.Warn("rate limiter error", slog.Any("error", err))
	}
}

// limiter keeps one bucket per key. Rates are properties of the current policy.
// Sweep from the idle end on access so no cleanup goroutine is needed.
func (g *Gateway) limiter(id string, rpm int) (*keyLimiter, error) {
	g.limitMu.Lock()
	defer g.limitMu.Unlock()
	now := g.o.now()
	remove := func(e *list.Element) {
		delete(g.limiters, e.Value.(*keyLimiter).id)
		g.limitOrder.Remove(e)
	}
	for e := g.limitOrder.Back(); e != nil && now.Sub(e.Value.(*keyLimiter).used) >= limiterIdle; e = g.limitOrder.Back() {
		remove(e)
	}
	if e := g.limiters[id]; e != nil {
		l := e.Value.(*keyLimiter)
		if l.rpm == rpm {
			l.used = now
			g.limitOrder.MoveToFront(e)
			return l, nil
		}
		remove(e)
	}
	local, err := resil.NewLimiter(resil.LimiterConfig{Rate: float64(rpm), Per: time.Minute, Burst: max(rpm/6, 1)})
	if err != nil {
		return nil, err
	}
	l := &keyLimiter{id: id, rpm: rpm, used: now, local: local}
	if g.o.Counters != nil {
		// A batch of a thirtieth of the limit saves round trips while
		// keeping what instances hold back small.
		cfg := resil.SharedLimiterConfig{
			MaxKeys: 1, Limit: rpm, Window: time.Minute, Batch: min(max(rpm/30, 1), 20),
			OnStoreError: g.warnLimiter,
		}
		if g.o.LimiterConfig != nil {
			cfg = g.o.LimiterConfig("weir_rpm", cfg)
		}
		l.shared, err = resil.NewSharedLimiter(g.o.Counters, "weir_rpm", cfg)
		if err != nil {
			return nil, err
		}
	}
	if len(g.limiters) >= maxLimiterKeys {
		remove(g.limitOrder.Back())
	}
	g.limiters[id] = g.limitOrder.PushFront(l)
	return l, nil
}
