package weir

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltick"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/trans"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/chatgpt"
	"github.com/luminyra/weir/internal/adapter/claude"
	"github.com/luminyra/weir/internal/adapter/moderation"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/ward"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/gateway"
)

const readHeaderTimeout, idleTimeout = 10 * time.Second, 2 * time.Minute

// The leases of the instance that probes, the one that reads quotas, the one
// that checks the pool proxies and the one that asks ward about members.
const (
	probeLease = "probe"
	quotaLease = "quota"
	proxyLease = "proxy-check"
	wardLease  = "ward-check"
)

// Service is the assembled weir process, which srv runs: the internal
// listener first, so that it answers while weir migrates, then the
// database setup, the usage writer and the alert dispatcher, the public
// listener and the background work. They stop in the reverse order, so
// the usage writer writes what the servers recorded while they drained.
type Service struct {
	lifecycle *srv.App
	runtime   *runtime
	logger    *slog.Logger
}

// Watch reloads live while the service runs: the price lists take effect
// at once, and a change of any setting tagged reload:"restart" is logged
// as one that waits for a restart. Call Watch before Run.
func (s *Service) Watch(live *conf.Live[config.Config]) {
	live.OnChange(func(_, next *config.Config) {
		if err := loadPrices(s.runtime.prices, next.Pricing, s.logger); err != nil {
			s.logger.Error("price lists not reloaded", slog.Any("error", err))
		}
	})
	watch(live, s.logger)
	s.lifecycle.Add(srv.Worker("config", live.Run))
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

func registerService(c *ioc.Container) {
	// The gateway, routing with the router, and the services bound to it.
	c.Provide(func(c *ioc.Container) (*runtime, error) {
		cfg, logger, st := c.Need[*config.Config](), c.Need[*slog.Logger](), c.Need[*persistence.Store]()
		ins, services := c.Need[*telemetry.Instruments](), c.Need[*compose.Services]()
		wire := c.Need[*provider.Wire]()
		a := &runtime{mode: cmp.Or(c.Need[Options]().Mode, "serve"), cfg: cfg, store: st, prices: c.Need[*pricing.Prices](), clients: c.Need[*clients](), logger: logger,
			tracer: ins.TracerProvider().Tracer(gateway.Instrumentation), counters: c.Need[*resil.SQLCounterStore](),
			services: services, mcp: c.Need[mcpCatalog]().Catalog, catalog: c.Need[*catalog.Catalog](), router: c.Need[*inference.Router](), wire: wire,
			poller: c.Need[*inference.QuotaPoller]()}
		if a.mode == "gateway" {
			id := cfg.Gateway.NodeID
			if id == "" {
				host, err := os.Hostname()
				if err != nil {
					return nil, fmt.Errorf("gateway hostname: %w", err)
				}
				id = host + "@" + cfg.Listen
			}
			a.node = &gatewayNode{id: id, owner: string(c.Need[instance]()), version: c.Need[Options]().Version, retry: make(chan struct{}, 1)}
		}
		metrics, err := gateway.NewMetrics(ins.MeterProvider())
		if err != nil {
			return nil, err
		}
		g := cfg.Gateway
		opts := gateway.Options{
			Keys: st, Wire: wire, Recorder: c.Need[*persistence.UsageWriter](), Ledger: c.Need[*persistence.UsageLedger](), Metrics: metrics,
			LingerTimeout: cfg.Usage.LingerTimeout, LingerLimit: cfg.Usage.LingerLimit, LingerLimitPerUser: cfg.Usage.LingerLimitPerUser,
			UnseenRate: cfg.Usage.UnseenTokensPerSecond, UnseenLimit: cfg.Usage.UnseenTokenLimit,
			TracerProvider: ins.TracerProvider(), Logger: logger, Version: c.Need[Options]().Version,
			MaxBodyBytes: g.MaxBodyBytes, MaxAttempts: g.MaxAttempts, DefaultMaxTokens: g.DefaultMaxTokens, MaxOutputTokens: g.MaxOutputTokens,
			StreamIdleTimeout: g.StreamIdleTimeout, DefaultRPM: g.DefaultRPM, DefaultTPM: g.DefaultTPM, AutoCache: g.AutoCache, OverloadCooldown: g.OverloadCooldown, RateLimitCooldown: g.RateLimitCooldown,
			MaxCooldown: g.MaxCooldown, AllowDirect: g.AllowDirect, HostedTools: g.HostedTools, KeyCacheTTL: g.KeyCacheTTL,
			Cooldowns: st, CredentialSlots: st, CredentialPacer: st, CallerSlots: st, CacheTTL: g.CacheTTL, Counters: a.counters,
			Disabler: services.Providers, LimiterConfig: c.Need[*otelresil.Metrics]().SharedLimiterConfig,
			SaveQuota: st.SaveQuota, QuotaRead: services.Watch.QuotaRead,
			OutOfCredit: services.Watch.OutOfCredit,
		}
		if m := cfg.Safety.Moderation; m.Enabled {
			opts.Moderator = moderation.New(moderation.Config{URL: m.URL, Key: m.Key, Model: m.Model, Timeout: m.Timeout,
				Transport: ins.HTTPTransport(http.DefaultTransport.(*http.Transport).Clone())})
			opts.ModerationFailOpen = m.OnFailure == config.FailOpen
		}
		if a.mcp != nil {
			opts.MCP = &gateway.MCPOptions{Catalog: a.mcp, Record: c.Need[*persistence.CallWriter]().Record}
		}
		if t := c.Need[tracker](); t.Tracker != nil {
			opts.Budget = t.Tracker
			if c.Need[notifier]().Notifier != nil {
				opts.OnSpend = services.Watch.Spent
			}
		}
		if g.ClaudeClientID != "" {
			flow := claude.New(g.ClaudeClientID, g.ClaudeClientSecret)
			opts.ClaudeToken = func(ctx context.Context, id, owner uuid.UUID) (string, error) {
				return st.LinkedToken(ctx, id, owner, upstream.PresetClaude, flow.Refresh)
			}
		}
		if g.ChatGPTPlan {
			opts.ChatGPTToken = st.ChatGPTToken
		}
		opts.SharedToken = func(ctx context.Context, id uuid.UUID, client *http.Client) (upstream.OAuthGrant, error) {
			return st.SharedToken(ctx, id, upstream.PresetGrok, gateway.SharedAhead, func(ctx context.Context, grant upstream.OAuthGrant) (upstream.OAuthGrant, error) {
				return a.grok.Refresh(ctx, client, grant)
			})
		}
		if a.gw, err = gateway.New(a.router, opts); err != nil {
			return nil, err
		}
		if _, err := otelmemo.Observe(ins, "api_keys", a.gw.KeyCache()); err != nil {
			return nil, err
		}
		services.Bind(a.gw, a.poller)
		if id := c.Need[*identity.Service](); id != nil {
			id.KeysRevoked = func(_ context.Context, ids []string) {
				for _, k := range ids {
					a.gw.ForgetKey(k)
				}
			}
		}
		return a, nil
	})
	c.Provide(func(c *ioc.Container) (*Service, error) {
		cfg, logger, a := c.Need[*config.Config](), c.Need[*slog.Logger](), c.Need[*runtime]()
		life := cfg.Lifecycle
		life.Logger = logger
		announcer, id := c.Need[membership]().announcer, c.Need[membership]().identity
		if announcer != nil && life.WithdrawTimeout == 0 {
			// The announcer withdraws the registration before the service
			// drains, within its own timeout.
			life.WithdrawTimeout = cmp.Or(cfg.Discovery.Announce.Timeout, 5*time.Second)
		}
		lifecycle, err := srv.New(life)
		if err != nil {
			return nil, srv.UsageError(err)
		}
		s := &Service{lifecycle: lifecycle, runtime: a, logger: logger}
		db := c.Need[*cask.DB]()
		lifecycle.Check("postgres", db.Ping)

		servers := map[string]*srv.HTTPServer{}
		// First, so that weir answers /livez while it migrates; probes and
		// scrapes are not traced.
		if !cfg.Internal.Disabled {
			servers["internal"] = lifecycle.InternalServer(cfg.Internal.Address, map[string]http.Handler{
				"GET /metrics": c.Need[*telemetry.Instruments]().PrometheusHandler(),
			})
			lifecycle.Add(srv.Serve("internal", servers["internal"]))
		}
		lifecycle.Add(srv.Hook("database", func(ctx context.Context) error { return setUp(ctx, cfg, db, a) }, nil))
		// Before the servers, so that it stops after them and writes what
		// they recorded while they drained.
		if a.node != nil {
			lifecycle.Check("gateway", a.node.ready)
			lifecycle.Add(srv.Hook("gateway-owner", nil, func(ctx context.Context) error {
				return a.store.LeaveGateway(ctx, a.node.id, a.node.owner)
			}), srv.Worker("gateway-heartbeat", a.heartbeat), srv.Worker("gateway-follow", a.follow))
		}
		lifecycle.Add(srv.Worker("usage", c.Need[*persistence.UsageWriter]().Run))
		lifecycle.Add(srv.Worker("usage-ledger", c.Need[*persistence.UsageLedger]().Run))
		if a.mcp != nil {
			lifecycle.Add(srv.Worker("mcp-calls", c.Need[*persistence.CallWriter]().Run))
		}
		if n := c.Need[notifier](); n.Notifier != nil {
			// Stops after the servers, which may still emit alerts.
			lifecycle.Add(srv.Serve("alerts", n.Dispatcher()))
		}
		// After the servers, whose last requests still add to it, and before
		// the alerts and the database it writes to.
		lifecycle.Add(srv.Hook("background", nil, inference.Drain))
		public, err := publicHandler(c, a)
		if err != nil {
			return nil, err
		}
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetUnencryptedHTTP2(true)
		if id != nil {
			// Mutual TLS, with HTTP/2 by ALPN; the calling service, such
			// as the gateway, by its certificate or service token.
			protocols.SetUnencryptedHTTP2(false)
			protocols.SetHTTP2(true)
			public = id.HTTP(public)
			lifecycle.Add(srv.Worker("identity", id.Run))
		}
		server := &http.Server{
			Handler: public, Protocols: protocols, TLSConfig: id.ServerTLS(),
			ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout,
			ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
			// No ReadTimeout or WriteTimeout: they would cut streams short.
		}
		server.RegisterOnShutdown(a.gw.StopLingering)
		servers["public"] = srv.HTTP(cfg.Listen, server)
		serve := srv.Serve("public", servers["public"])
		if id := c.Need[*identity.Service](); a.node == nil && id != nil && cfg.Ward.Events.URL != "" {
			e := cfg.Ward.Events
			users, machines, deleted, err := ward.NewConsumers(c.Need[jetstream.JetStream](), ward.EventsConfig{Stream: e.Stream, SubjectPrefix: e.SubjectPrefix, Group: e.Group},
				id, newAppGone(c, id), logger, oteldove.Middleware(c.Need[*telemetry.Instruments]()))
			if err != nil {
				return nil, srv.UsageError(fmt.Errorf("ward.events: %w", err))
			}
			// Stopped at once, so that an event under way takes no time from
			// the requests that finish.
			serve = srv.Together(serve, srv.Serve("ward-user-events", users), srv.Serve("ward-machine-events", machines), srv.Serve("ward-app-events", deleted))
		}
		lifecycle.Add(serve)
		if announcer != nil {
			lifecycle.Add(srv.Serve("announce", announcer))
		}
		addWorkers(c, lifecycle, a)
		if started := c.Need[Options]().Started; started != nil {
			lifecycle.Add(srv.Hook("started", func(context.Context) error {
				addrs := map[string]net.Addr{}
				for name, s := range servers {
					addrs[name] = s.Addr()
				}
				started(addrs)
				return nil
			}, nil))
		}
		for name, s := range servers {
			lifecycle.Add(srv.Hook("log-"+name, func(context.Context) error {
				logger.Info("listening", slog.String("listener", name), slog.String("address", s.Addr().String()))
				return nil
			}, nil))
		}
		return s, nil
	})
}

// setUp migrates the database when cfg says so, claims its schema for a
// team gateway, seals the credentials of an old key with the current one,
// and loads the configuration the gateway serves.
func setUp(ctx context.Context, cfg *config.Config, db *cask.DB, a *runtime) error {
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if a.node != nil {
		return a.reload(ctx)
	}
	if cfg.Migrate {
		if err := persistence.MigrateAll(ctx, db, a.store); err != nil {
			return err
		}
	}
	if n, err := a.store.ResealCredentials(ctx); err != nil {
		return fmt.Errorf("reseal credentials: %w", err)
	} else if n > 0 {
		a.logger.Info("credentials sealed with the current key", slog.Int("credentials", n))
	}
	return a.reload(ctx)
}

// publicHandler serves the model APIs, the admin API and, with ward, ward's webhooks, with the access log and the server
// spans.
func publicHandler(c *ioc.Container, a *runtime) (http.Handler, error) {
	cfg, logger := c.Need[*config.Config](), c.Need[*slog.Logger]()
	mux := http.NewServeMux()
	if a.node != nil {
		mux.Handle(admin.Prefix, http.NotFoundHandler())
		mux.Handle("/", a.node.admit(a.gw))
	} else {
		if err := mountAdmin(c, a, mux); err != nil {
			return nil, err
		}
		if a.mode != "control" {
			mux.Handle("/", a.gw)
		}
	}
	var handler http.Handler = mux
	if cfg.AccessLog {
		// Gemini's API has the key in the query. An end user's ID is an
		// application's own, and so is the cursor made of one.
		handler = sl.HTTPMiddleware(logger, sl.HTTPConfig{SecretKeys: []string{"key", "end_user", "after"}, RequestIDHeader: "X-Request-Id"})(handler)
	}
	// Outside the access log, so that it records the client a trusted
	// proxy names.
	handler = trans.TrustProxies(cfg.TrustedProxies...)(handler)
	// Outermost, so that the access log records the server span, which
	// continues a trace the client sent in traceparent.
	return c.Need[*telemetry.Instruments]().HTTP(handler), nil
}

func mountAdmin(c *ioc.Container, a *runtime, mux *http.ServeMux) error {
	cfg, logger := a.cfg, a.logger
	opts := admin.Options{Mode: a.mode, Services: a.services.Admin(), Auth: a.gw}
	if g := cfg.Gateway; g.ClaudeClientID != "" {
		opts.Claude = claude.New(g.ClaudeClientID, g.ClaudeClientSecret)
	}
	if cfg.Gateway.ChatGPTPlan {
		opts.ChatGPT = &chatgpt.Flow{}
	}
	opts.Grok = grokFlow{a}

	if id := c.Need[*identity.Service](); id != nil {
		opts.Tokens = id
		opts.Ward = &admin.WardSignIn{Issuer: strings.TrimSuffix(cfg.Ward.Issuer, "/"), ClientID: cfg.Ward.SignInApp()}
		if w := cfg.Ward.Webhook; w.Configured() {
			h, err := ward.Webhook(ward.WebhookConfig{Secrets: w.Secrets, AppSecrets: w.AppSecrets}, id, newAppGone(c, id), logger)
			if err != nil {
				return fmt.Errorf("ward.webhook: %w", err)
			}
			mux.Handle("POST "+w.Path, h)
		}
	}
	var api http.Handler = admin.New(opts)
	if len(cfg.Admin.CORSOrigins) > 0 {
		api = trans.CORS(cfg.Admin.CORS())(api)
	}
	mux.Handle(admin.Prefix, api)
	return nil
}

// addWorkers adds the background work: the configuration's notifications
// and the scheduled jobs. The leases that the jobs hold go once they stopped.
func addWorkers(c *ioc.Container, lifecycle *srv.App, a *runtime) {
	st, holder := c.Need[*persistence.Store](), c.Need[instance]()
	lifecycle.Add(
		srv.Worker("listen", func(ctx context.Context) error { a.listen(ctx); return nil }),
		srv.Hook("leases", nil, func(ctx context.Context) error {
			for _, name := range []string{probeLease, quotaLease, proxyLease, wardLease} {
				if err := (leases{st: st, name: name, instance: holder}).release(ctx); err != nil {
					a.logger.WarnContext(ctx, "cannot release a lease; it lapses by itself", slog.String("lease", name), slog.Any("error", err))
				}
			}
			return nil
		}),
		srv.Worker("jobs", func(ctx context.Context) error {
			s := newJobs(c, a)
			if err := s.Start(ctx); err != nil {
				return err
			}
			<-ctx.Done()
			// Jobs under way are canceled, so that they take no time from
			// the requests that finish.
			return s.Close()
		}),
	)
}

// newJobs schedules the refresh of the configuration, maintenance, alerts on
// keys about to expire, the spend caps, the sweep of budget holds, the catalog sync, the quota reads,
// the prober, the proxy checks and the check of members at ward.
func newJobs(c *ioc.Container, a *runtime) *tick.Scheduler {
	cfg, st, ins := c.Need[*config.Config](), c.Need[*persistence.Store](), c.Need[*telemetry.Instruments]()
	claim := func(name string) func(context.Context, time.Duration) (bool, error) {
		return leases{st: st, name: name, instance: c.Need[instance]()}.claim
	}
	s := &tick.Scheduler{Logger: a.logger, Observe: oteltick.Observe(ins, nil)}
	// add schedules a job that logs its failures and traces its runs itself.
	add := func(name string, at tick.Schedule, run func(context.Context)) {
		s.Add(tick.Job{Name: name, Schedule: at, Run: func(ctx context.Context) error { run(ctx); return nil }})
	}
	if cfg.ReloadInterval > 0 {
		add("config.reload", tick.Every(cfg.ReloadInterval), a.refresh)
	}
	add("spend-caps", atStart(inference.SpendCapInterval), c.Need[*inference.SpendCaps]().Round)
	if a.node != nil {
		return s
	}
	if !cfg.Quota.Disabled {
		add("quota.refresh", atStart(a.poller.Interval()), a.poller.Poll)
	}
	if p := cfg.Probe; !p.Disabled {
		prober := a.gw.NewProber(gateway.ProberOptions{
			Interval: p.Interval, MinBackoff: p.MinBackoff, MaxBackoff: p.MaxBackoff, Timeout: p.Timeout,
			Recover: a.services.Providers.RecoverProvider, RecoverCredential: a.services.Providers.RecoverCredential, Clear: st.ClearCooldown,
			Lease: claim(probeLease),
		})
		add("probe", tick.Every(prober.Interval()), prober.Probe)
	}
	s.Add(
		oteltick.Job(ins, tick.Job{Name: "maintenance", Schedule: atStart(time.Hour), Run: func(ctx context.Context) error { a.maintain(ctx); return nil }}),
		oteltick.Job(ins, tick.Job{Name: "keys.expiry", Schedule: atStart(time.Hour), Run: func(ctx context.Context) error { a.services.Watch.KeysExpiring(ctx); return nil }}),
		oteltick.Job(ins, tick.Job{Name: "proxy.check", Schedule: tick.Every(cfg.Proxy.CheckInterval),
			Run: a.checkProxies(cfg.Proxy.CheckInterval, claim(proxyLease))}),
	)
	if job := newWardCheck(c, claim(wardLease)); job != nil {
		s.Add(oteltick.Job(ins, tick.Job{Name: "ward.check", Schedule: atStart(cfg.Ward.CheckInterval), Run: job}))
	}
	if t := c.Need[tracker](); t.Tracker != nil {
		s.Add(oteltick.Job(ins, tick.Job{Name: "budgets.sweep", Schedule: tick.Every(time.Minute),
			Run: func(ctx context.Context) error { _, err := t.Sweep(ctx); return err }}))
	}
	if !cfg.Catalog.Disabled {
		// Several times an interval, so that another instance's claim does
		// not delay a sync by a whole interval.
		each := min(max(cfg.Catalog.Interval/4, time.Minute), time.Hour)
		s.Add(oteltick.Job(ins, tick.Job{Name: "catalog.sync", Schedule: atStart(each), Run: a.syncCatalogs}))
	}
	return s
}

// startSchedule runs a job when the scheduler starts, then as Schedule says.
type startSchedule struct {
	tick.Schedule
	started bool
}

// atStart is tick.Every with a run at the start.
func atStart(d time.Duration) tick.Schedule { return &startSchedule{Schedule: tick.Every(d)} }

// Next returns the next run after after, at once when first asked.
func (s *startSchedule) Next(after time.Time) time.Time {
	if !s.started {
		s.started = true
		return after.Add(1)
	}
	return s.Schedule.Next(after)
}

// grokFlow links Grok subscriptions through the egress of the provider
// they are for, so that a proxied provider signs in from where it calls.
type grokFlow struct{ a *runtime }

func (f grokFlow) client(name string) *http.Client {
	if up, ok := f.a.gw.State().Upstream(name); ok && up.Client != nil {
		return up.Client
	}
	return http.DefaultClient
}

func (f grokFlow) Begin(ctx context.Context, owner, provider uuid.UUID, name string) (upstream.DeviceAuthorization, error) {
	return f.a.grok.Begin(ctx, f.client(name), owner, provider)
}

func (f grokFlow) Complete(ctx context.Context, owner, provider uuid.UUID, name string) (upstream.OAuthGrant, error) {
	return f.a.grok.Complete(ctx, f.client(name), owner, provider)
}
