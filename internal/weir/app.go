// Package weir runs weir: it loads the configuration, opens the database,
// serves the model and admin APIs and the internal address, reloads when
// the database configuration changes, and shuts down.
package weir

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/toll/budget"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/alerts"
	"github.com/luminyra/weir/internal/catalog"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/gateway"
	"github.com/luminyra/weir/internal/pricing"
	"github.com/luminyra/weir/internal/usage"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Options are the parts of Run that a test or a main function chooses.
type Options struct {
	// Version is reported in telemetry and the upstream User-Agent.
	Version string
	// Log receives the log; nil means standard error.
	Log io.Writer
	// Lookup reads the environment; nil means os.LookupEnv.
	Lookup func(string) (string, bool)
	// Started, when set, is called once every listener accepts, with the
	// bound address of each by name: "public" and "internal".
	Started func(map[string]net.Addr)
}

const readHeaderTimeout, idleTimeout = 10 * time.Second, 2 * time.Minute

// Program returns how weir loads its configuration: the file that -config
// or WEIR_CONFIG names, then WEIR_* environment variables.
func Program(lookup func(string) (string, bool)) conf.Program {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	return conf.Program{Name: "weir", Decode: config.Decode, Keys: "yaml", Env: true, Lookup: lookup}
}

// Load reads the configuration once.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (config.Config, error) {
	program := Program(lookup)
	program.Output = out
	cfg, err := program.Load[config.Config](args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		err = srv.UsageError(err)
	}
	return cfg, err
}

// Open opens the database and the store. keys may be nil for commands
// that read no provider.
func Open(cfg *config.Config, keys *safe.Keyring, hook cask.Hook) (*cask.DB, *store.Store, error) {
	db, err := cask.Open("pgx", cfg.Database, cask.Config{Dialect: cask.Postgres, Hook: hook})
	if err != nil {
		return nil, nil, fmt.Errorf("database: %w", err)
	}
	return db, store.New(db, keys), nil
}

// Migrate applies weir's schema and the budget schema.
func Migrate(ctx context.Context, db *cask.DB, st *store.Store) error {
	if err := st.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	bs, err := budget.NewPostgresStore(db.Pool())
	if err != nil {
		return err
	}
	if err := bs.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate budgets: %w", err)
	}
	if err := alerts.Migrate(ctx, db.Pool()); err != nil {
		return fmt.Errorf("migrate alerts: %w", err)
	}
	return nil
}

type app struct {
	cfg      *config.Config
	store    *store.Store
	gw       *gateway.Gateway
	prices   *pricing.Prices
	clients  *clients
	logger   *slog.Logger
	tracer   trace.Tracer
	counters *resil.SQLCounterStore
	alerts   *alerts.Notifier // nil when alerts are off
	tracker  *budget.Tracker
	loc      *time.Location
	spendMu  sync.Mutex
	checked  map[string]time.Time // budget subjects by when their thresholds were last checked

	syncer    *catalog.Syncer
	catalog   *catalog.Catalog
	catalogAt time.Time // when the loaded catalog was synced

	mu        sync.Mutex // serializes reloads
	lastError string

	// instance names this process to the leases it holds.
	instance string
}

// probeLease is the lease of the instance that probes.
const probeLease = "probe"

// Run serves until ctx ends. args are the command-line arguments.
func Run(ctx context.Context, args []string, o Options) error {
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	program := Program(o.Lookup)
	program.Output = out
	live, err := program.Watch[config.Config](args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return srv.UsageError(err)
	}
	cfg := live.Get()
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)

	tc := cfg.Telemetry
	tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
	ins, err := telemetry.Setup(ctx, tc, telemetry.WithService("weir", o.Version), telemetry.WithErrorLogger(logger))
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ins.Shutdown(ctx); err != nil {
			logger.Warn("telemetry not flushed", slog.Any("error", err))
		}
	}()

	keys, err := cfg.Secrets.Keyring()
	if err != nil {
		return srv.UsageError(err)
	}
	db, st, err := Open(cfg, keys, otelcask.Hook(ins))
	if err != nil {
		return srv.UsageError(err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if cfg.Migrate {
		if err := Migrate(ctx, db, st); err != nil {
			return err
		}
	}
	if err := st.ClaimWorkspace(ctx, "team"); err != nil {
		return err
	}
	if n, err := st.ResealCredentials(ctx); err != nil {
		return fmt.Errorf("reseal credentials: %w", err)
	} else if n > 0 {
		logger.Info("credentials sealed with the current key", slog.Int("credentials", n))
	}

	a := &app{cfg: cfg, store: st, prices: pricing.New(), logger: logger, tracer: ins.TracerProvider().Tracer(gateway.Instrumentation),
		clients: newClients(cfg.Gateway, ins), catalog: &catalog.Catalog{}, syncer: newSyncer(cfg.Catalog, st, ins),
		instance: uuid.NewV7().String()}
	if err := a.loadPrices(cfg.Pricing); err != nil {
		return srv.UsageError(err)
	}
	live.OnChange(func(_, next *config.Config) {
		if err := a.loadPrices(next.Pricing); err != nil {
			logger.Error("price lists not reloaded", slog.Any("error", err))
		}
	})
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			logger.Warn("configuration change needs a restart", slog.Any("error", err))
			return
		}
		logger.Error("configuration not reloaded", slog.Any("error", err))
	})

	var tracker *budget.Tracker
	if !cfg.Budgets.Disabled {
		bs, err := budget.NewPostgresStore(db.Pool())
		if err != nil {
			return err
		}
		loc, _ := cfg.Budgets.Location() // validated
		if tracker, err = budget.New(bs, budget.Config{Location: loc, HoldTTL: cfg.Budgets.HoldTTL, Logger: logger}); err != nil {
			return err
		}
		defer tracker.Close()
	}
	metrics, err := gateway.NewMetrics(ins.MeterProvider())
	if err != nil {
		return err
	}
	writer := usage.New(st, usage.Config{Buffer: cfg.Usage.Buffer, Batch: cfg.Usage.Batch, Interval: cfg.Usage.Interval,
		Logger: logger, TracerProvider: ins.TracerProvider()})
	g := cfg.Gateway
	opts := gateway.Options{
		Keys: st, Prices: a.prices, Recorder: writer, Disabler: disabler{a}, Metrics: metrics,
		TracerProvider: ins.TracerProvider(), Logger: logger, Version: o.Version,
		MaxBodyBytes: g.MaxBodyBytes, MaxAttempts: g.MaxAttempts, DefaultMaxTokens: g.DefaultMaxTokens, MaxOutputTokens: g.MaxOutputTokens, Catalog: a.catalog,
		DefaultRPM: g.DefaultRPM, OverloadCooldown: g.OverloadCooldown, RateLimitCooldown: g.RateLimitCooldown,
		MaxCooldown: g.MaxCooldown, AllowDirect: g.AllowDirect, KeyCacheTTL: g.KeyCacheTTL,
		Cooldowns: st, CacheTTL: g.CacheTTL, MaxSessions: g.MaxSessions,
	}
	if g.ShareSessions {
		opts.Sessions = st
	}
	if a.counters, err = resil.NewSQLCounterStore(db.Pool(), store.CounterTable); err != nil {
		return err
	}
	opts.Counters = a.counters
	if tracker != nil {
		opts.Budget = tracker
		a.tracker = tracker
		a.loc, _ = cfg.Budgets.Location() // validated
	}
	if !cfg.Alerts.Disabled {
		static := make([]alert.Endpoint, len(cfg.Alerts.Endpoints))
		for i, e := range cfg.Alerts.Endpoints {
			static[i] = e.Endpoint()
		}
		a.alerts, err = alerts.New(db.Pool(), st, alerts.Config{
			Static: static, AllowPrivateNetworks: cfg.Alerts.AllowPrivateNetworks, TxOf: db.TxOf, Logger: logger, Telemetry: ins,
		})
		if err != nil {
			return err
		}
		if tracker != nil {
			opts.OnSpend = a.spent
		}
	}
	data, err := a.data(ctx)
	if err != nil {
		return err
	}
	if a.gw, err = gateway.New(gateway.Build(data, a.clients.get), opts); err != nil {
		return err
	}
	a.report(ctx, a.gw.State())
	poller := a.gw.NewQuotaPoller(gateway.QuotaOptions{
		Interval: cfg.Quota.Interval, Refresh: cfg.Quota.Refresh, Timeout: cfg.Quota.Timeout,
		Save: st.SaveQuota, Read: a.quotaRead,
		Lease: func(ctx context.Context, ttl time.Duration) (bool, error) {
			return st.ClaimLease(ctx, quotaLease, a.instance, ttl)
		},
		Release: func(ctx context.Context) error { return st.ReleaseLease(ctx, quotaLease, a.instance) },
	})
	adminOpts := admin.Options{TrustedWard: cfg.TrustedWard, Store: st, Gateway: a.gw, Tracker: tracker, Reload: a.reload, Logger: logger, ReadQuota: poller.ReadProvider,
		Prices: a.prices, Catalog: a.catalog, SyncCatalog: func(ctx context.Context) ([]catalog.Report, error) { return a.syncCatalog(ctx, true) }}
	if a.alerts != nil {
		adminOpts.Alerts = a.alerts
	}
	api := admin.New(adminOpts)

	life := cfg.Lifecycle
	life.Logger = logger
	service := srv.New(life)
	// Registered first, so it stops last and writes what the servers
	// recorded while they drained.
	service.Add(srv.Worker("usage", writer.Run))
	if a.alerts != nil {
		// Stops after the servers, which may still emit alerts.
		service.Add(srv.Serve("alerts", a.alerts.Dispatcher()))
	}

	servers := map[string]*srv.HTTPServer{}
	// The internal listener serves probes and scrapes, which are not traced.
	if !cfg.Internal.Disabled {
		mux := http.NewServeMux()
		mux.Handle("GET /livez", srv.LiveHandler())
		mux.Handle("GET /readyz", service.ReadyHandler())
		mux.Handle("GET /metrics", ins.PrometheusHandler())
		servers["internal"] = srv.HTTP(cfg.Internal.Address, &http.Server{
			Handler: mux, ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout,
		})
		service.Add(srv.Serve("internal", servers["internal"]))
	}

	mux := http.NewServeMux()
	mux.Handle(admin.Prefix, api)
	mux.Handle("/", a.gw)
	handler := http.Handler(mux)
	if cfg.AccessLog {
		handler = sl.HTTPMiddleware(logger, sl.HTTPConfig{RequestIDHeader: "X-Request-Id"})(handler)
	}
	// Outermost, so that the access log records the server span, which
	// continues a trace the client sent in traceparent.
	handler = ins.HTTP(handler)
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	servers["public"] = srv.HTTP(cfg.Listen, &http.Server{
		Handler: handler, Protocols: protocols,
		ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout,
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
		// No ReadTimeout or WriteTimeout: they would cut streams short.
	})
	service.Add(srv.Serve("public", servers["public"]))
	service.Add(
		srv.Worker("config", live.Run),
		srv.Worker("listen", func(ctx context.Context) error { a.listen(ctx); return nil }),
		srv.Worker("refresh", func(ctx context.Context) error { a.every(ctx, cfg.ReloadInterval, a.refresh); return nil }),
		srv.Worker("maintenance", func(ctx context.Context) error {
			maintain := a.job("maintenance", a.maintain)
			maintain(ctx)
			a.every(ctx, time.Hour, maintain)
			return nil
		}),
		srv.Worker("key-expiry", func(ctx context.Context) error {
			check := a.job("keys.expiry", a.keysExpiring)
			check(ctx)
			a.every(ctx, time.Hour, check)
			return nil
		}),
	)
	if !cfg.Catalog.Disabled {
		service.Add(srv.Worker("catalog", a.syncLoop))
	}
	if !cfg.Quota.Disabled {
		service.Add(srv.Worker("quota", poller.Run))
	}
	if p := cfg.Probe; !p.Disabled {
		prober := a.gw.NewProber(gateway.ProberOptions{
			Interval: p.Interval, MinBackoff: p.MinBackoff, MaxBackoff: p.MaxBackoff, Timeout: p.Timeout,
			Recover: a.recoverProvider, RecoverCredential: a.recoverCredential, Clear: st.ClearCooldown,
			Lease: func(ctx context.Context, ttl time.Duration) (bool, error) {
				return st.ClaimLease(ctx, probeLease, a.instance, ttl)
			},
			Release: func(ctx context.Context) error { return st.ReleaseLease(ctx, probeLease, a.instance) },
		})
		service.Add(srv.Worker("probe", prober.Run))
	}
	if o.Started != nil {
		service.Add(srv.Hook("started", func(context.Context) error {
			addrs := map[string]net.Addr{}
			for name, s := range servers {
				addrs[name] = s.Addr()
			}
			o.Started(addrs)
			return nil
		}, nil))
	}
	for name, s := range servers {
		service.Add(srv.Hook("log-"+name, func(context.Context) error {
			logger.Info("listening", slog.String("listener", name), slog.String("address", s.Addr().String()))
			return nil
		}, nil))
	}
	return service.Run(ctx)
}

// loadPrices reads the price lists of the configuration.
func (a *app) loadPrices(p config.Pricing) error {
	entries, err := p.Catalog()
	if err != nil {
		return err
	}
	if err := a.prices.SetCatalog(entries); err != nil {
		return fmt.Errorf("pricing.catalog_file: %w", err)
	}
	a.prices.SetFallback(p.Fallback.Price())
	if p.LiteLLMFile != "" {
		n, err := a.prices.LoadLiteLLM(p.LiteLLMFile)
		if err != nil {
			return fmt.Errorf("pricing.litellm_file: %w", err)
		}
		a.logger.Info("LiteLLM prices loaded", slog.Int("models", n))
	}
	return nil
}

// data reads the configuration the gateway serves.
func (a *app) data(ctx context.Context) (gateway.Data, error) {
	var d gateway.Data
	var err error
	if d.Members, err = a.store.Members(ctx); err != nil {
		return d, err
	}
	if d.Projects, err = a.store.Projects(ctx); err != nil {
		return d, err
	}
	if d.Providers, err = a.store.Providers(ctx); err != nil {
		return d, err
	}
	if d.Routes, err = a.store.Routes(ctx); err != nil {
		return d, err
	}
	if d.Models, err = a.store.Models(ctx); err != nil {
		return d, err
	}

	a.prices.SetModels(d.Models)
	a.loadCatalog(ctx)
	return d, nil
}

// reload applies the database configuration.
func (a *app) reload(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, err := a.data(ctx)
	if err != nil {
		a.lastError = err.Error()
		a.logger.ErrorContext(ctx, "configuration not reloaded; the previous one stays", slog.Any("error", err))
		return err
	}
	cools, err := a.store.Cooldowns(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot read shared cooldowns", slog.Any("error", err))
	}
	quotas, err := a.store.Quotas(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot read quotas", slog.Any("error", err))
	}
	st := gateway.Build(d, a.clients.get)
	a.gw.Apply(st)
	a.gw.ApplyCooldowns(cools...)
	a.gw.ApplyQuotas(quotas...)
	a.gw.ForgetKeys()
	a.lastError = ""
	a.report(ctx, st)
	return nil
}

func (a *app) report(ctx context.Context, st *gateway.State) {
	for _, p := range st.Problems {
		a.logger.WarnContext(ctx, "configuration problem", slog.String("problem", p))
	}
	for _, u := range a.gw.Unpriced(time.Now()) {
		if u.Fallback {
			continue
		}
		a.logger.WarnContext(ctx, "routed model has no price; keys under a budget cannot use it",
			slog.String("route", u.Route), slog.String("provider", u.Provider), slog.String("model", u.Model))
	}
	a.logger.DebugContext(ctx, "configuration applied", slog.Int("routes", len(st.Routes())))
}

// refresh reloads the configuration in a trace of its own.
func (a *app) refresh(ctx context.Context) {
	ctx, span := a.tracer.Start(ctx, "config.reload", trace.WithNewRoot())
	defer span.End()
	if err := a.reload(ctx); err != nil {
		span.SetStatus(codes.Error, err.Error())
	}
}

// job runs fn in a trace of its own, as each run of a background job is.
func (a *app) job(name string, fn func(context.Context)) func(context.Context) {
	return func(ctx context.Context) {
		ctx, span := a.tracer.Start(ctx, name, trace.WithNewRoot())
		defer span.End()
		fn(ctx)
	}
}

// maintain creates the coming usage partitions, drops those past the
// retention, and sweeps expired shared state.
func (a *app) maintain(ctx context.Context) {
	if n, err := a.store.EnsurePartitions(ctx, a.cfg.Usage.PartitionsAhead); err != nil {
		a.logger.ErrorContext(ctx, "cannot create usage partitions", slog.Any("error", err))
	} else if n > 0 {
		a.logger.InfoContext(ctx, "usage partitions created", slog.Int("partitions", n))
	}
	if keep := a.cfg.Usage.Retention; keep > 0 {
		dropped, err := a.store.DropUsageBefore(ctx, time.Now().Add(-keep))
		if err != nil {
			a.logger.ErrorContext(ctx, "cannot drop old usage", slog.Any("error", err))
		}
		if len(dropped) > 0 {
			a.logger.InfoContext(ctx, "old usage partitions dropped", slog.Any("partitions", dropped))
		}
	}
	if _, err := a.store.SweepCooldowns(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep cooldowns", slog.Any("error", err))
	}
	if _, err := a.store.SweepAffinity(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep sessions", slog.Any("error", err))
	}
	if _, err := a.store.SweepQuotas(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep quotas", slog.Any("error", err))
	}
	if _, err := a.store.SweepAlertClaims(ctx, time.Now().AddDate(0, 0, -60)); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep alert claims", slog.Any("error", err))
	}
	if a.counters != nil {
		if _, err := a.counters.DeleteExpired(ctx); err != nil {
			a.logger.WarnContext(ctx, "cannot sweep rate counters", slog.Any("error", err))
		}
	}
}

// every runs fn each interval until ctx ends.
func (a *app) every(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	if interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn(ctx)
		}
	}
}

// listen reloads on each notification on the configuration channel, and
// once after each reconnect, until ctx ends.
func (a *app) listen(ctx context.Context) {
	dsn, err := DSN(a.cfg.Database)
	if err != nil {
		a.logger.Error("configuration notifications off", slog.Any("error", err))
		return
	}
	backoff := time.Second
	for ctx.Err() == nil {
		err := a.listenOnce(ctx, dsn, func() { backoff = time.Second })
		if ctx.Err() != nil {
			return
		}
		a.logger.Warn("configuration notifications interrupted", slog.Any("error", err), slog.Duration("retry", backoff))
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (a *app) listenOnce(ctx context.Context, dsn string, connected func()) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(ctx)
	}()
	for _, ch := range []string{store.Channel, store.HealthChannel, store.QuotaChannel} {
		if _, err := conn.Exec(ctx, "LISTEN "+ch); err != nil {
			return err
		}
	}
	connected()
	a.refresh(ctx) // catch up on what was missed
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if n.Channel == store.QuotaChannel {
			if q, err := store.ParseQuota(n.Payload); err == nil {
				a.gw.ApplyQuotas(q)
			}
			continue
		}
		if n.Channel == store.HealthChannel {
			if c, err := store.ParseCooldown(n.Payload); err == nil {
				a.gw.ApplyCooldowns(c)
			}
			continue
		}
		a.refresh(ctx)
	}
}

// DSN returns the connection URL of a pool configuration, with its
// password.
func DSN(p cask.PoolConfig) (string, error) {
	if p.Password == "" {
		return p.URL, nil
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.User == nil {
		return "", errors.New("database.url: must be a URL with a user when database.password is set")
	}
	u.User = url.UserPassword(u.User.Username(), p.Password)
	return u.String(), nil
}

// recoverProvider turns on a provider that weir turned off once a probe
// succeeded, and makes every instance reload.
func (a *app) recoverProvider(ctx context.Context, p upstream.Provider) (bool, error) {
	changed, err := a.store.EnableProvider(ctx, p.ID)
	if err != nil || !changed {
		return changed, err
	}
	a.emit(ctx, alerts.ProviderRecoveredEvent(p.Name))
	if err := a.store.Notify(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	return true, a.reload(ctx)
}

// disabler records a refused credential, or a provider without one, and
// makes every instance reload.
type disabler struct{ a *app }

func (d disabler) DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	changed, err := d.a.store.DisableProvider(ctx, id, reason)
	if err != nil || !changed {
		return changed, err
	}
	if p, err := d.a.store.Provider(ctx, id); err == nil {
		d.a.emit(ctx, alerts.ProviderDisabledEvent(p.Name, reason))
	}
	if err := d.a.store.Notify(ctx); err != nil {
		d.a.logger.WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	return true, d.a.reload(ctx)
}

func (d disabler) DisableCredential(ctx context.Context, provider, id uuid.UUID, reason string) (bool, error) {
	changed, err := d.a.store.DisableCredential(ctx, id, reason)
	if err != nil || !changed {
		return changed, err
	}
	if p, err := d.a.store.Provider(ctx, provider); err == nil {
		for _, c := range p.Credentials {
			if c.ID == id {
				d.a.emit(ctx, alerts.CredentialDisabledEvent(p.Name, c.Label, reason))
			}
		}
	}
	if err := d.a.store.Notify(ctx); err != nil {
		d.a.logger.WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	return true, d.a.reload(ctx)
}

// recoverCredential turns on a credential that weir turned off once a
// probe succeeded, and makes every instance reload.
func (a *app) recoverCredential(ctx context.Context, p upstream.Provider, c upstream.Credential) (bool, error) {
	changed, err := a.store.EnableCredential(ctx, c.ID)
	if err != nil || !changed {
		return changed, err
	}
	a.emit(ctx, alerts.CredentialRecoveredEvent(p.Name, c.Label))
	if err := a.store.Notify(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	return true, a.reload(ctx)
}
