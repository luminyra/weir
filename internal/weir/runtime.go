package weir

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	transclient "github.com/luminyra/trans/client"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/catalog/presets"
	"github.com/luminyra/weir/internal/adapter/grok"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/application/inference"
	appmcp "github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/port/gateway"
)

// runtime keeps the gateway's configuration current: it reads members,
// routes, prices and catalogs from the database at start, on each change
// notification and on a timer, and does the maintenance that the
// instances share.
type runtime struct {
	mode            string
	node            *gatewayNode // only in gateway mode
	pendingRevision int64        // protected by mu until the router accepts the snapshot
	cfg             *config.Config
	store           *persistence.Store
	gw              *gateway.Gateway
	router          *inference.Router
	wire            inference.Resolver
	poller          *inference.QuotaPoller
	prices          *pricing.Prices
	clients         *clients
	logger          *slog.Logger
	tracer          trace.Tracer
	counters        *resil.SQLCounterStore
	services        *compose.Services
	mcp             *appmcp.Catalog // nil when the MCP gateway is off
	catalog         *catalog.Catalog
	grok            grok.Flow // links and refreshes Grok subscriptions

	catalogAt time.Time // when the loaded catalog was synced

	mu sync.Mutex // serializes reloads
}

// loadPrices reads the price lists of the configuration into prices.
func loadPrices(prices *pricing.Prices, p config.Pricing, logger *slog.Logger) error {
	entries, err := p.Catalog()
	if err != nil {
		return err
	}
	if err := prices.SetCatalog(entries); err != nil {
		return fmt.Errorf("pricing.catalog_file: %w", err)
	}
	prices.SetFallback(p.Fallback.Price())
	prices.SetCNYPerUSD(p.CNYPerUSD)
	models, err := presets.Load(p.CNYPerUSD)
	if err != nil {
		return err
	}
	if err := prices.SetPresets(models); err != nil {
		return err
	}
	if p.LiteLLMFile != "" {
		n, err := prices.LoadLiteLLM(p.LiteLLMFile)
		if err != nil {
			return fmt.Errorf("pricing.litellm_file: %w", err)
		}
		logger.Info("LiteLLM prices loaded", slog.Int("models", n))
	}
	return nil
}

// newSyncer returns the catalog syncer. Its client retries transient
// failures, bounds each fetch and needs no guard: an admin chose the URLs.
func newSyncer(cfg config.Catalog, st catalog.Store, ins *telemetry.Instruments, metrics *otelresil.Metrics) *catalog.Syncer {
	var transport http.RoundTripper = http.DefaultTransport.(*http.Transport).Clone()
	if ins != nil {
		// Inside the retries, so that each try has a client span.
		transport = ins.HTTPTransport(transport)
	}
	client := &http.Client{Transport: transclient.Chain(transport,
		transclient.Retry(metrics.Retry("catalog", resil.Retry{Attempts: 3, Delay: 2 * time.Second, Jitter: 0.2})),
		transclient.Timeout(cfg.Timeout))}
	return catalog.NewSyncer(catalog.Config{
		ModelsDevURL: cfg.ModelsDevURL, LiteLLMURL: cfg.LiteLLMURL, Interval: cfg.Interval,
		MaxBytes: cfg.MaxBytes, Client: client,
	}, st)
}

// data reads the configuration the gateway serves.
func (a *runtime) data(ctx context.Context) (inference.Data, error) {
	var d inference.Data
	var err error
	if d.Members, err = a.store.Members(ctx); err != nil {
		return d, err
	}
	if d.Projects, err = a.store.Projects(ctx); err != nil {
		return d, err
	}
	if a.node != nil {
		a.pendingRevision, d.Routes, d.Providers, err = a.store.PublishedGateway(ctx)
		if err != nil {
			return d, err
		}
	} else if d.Providers, err = a.store.Providers(ctx); err != nil {
		return d, err
	} else if d.Routes, err = a.store.Routes(ctx); err != nil {
		return d, err
	}
	if d.Models, err = a.store.Models(ctx); err != nil {
		return d, err
	}
	if d.Safety, err = a.store.SafetyPolicies(ctx); err != nil {
		return d, err
	}
	return d, nil
}

// reload applies the database configuration. When it fails, the previous
// configuration serves on.
func (a *runtime) reload(ctx context.Context) (err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer a.gw.ForgetKeys()
	if a.node != nil {
		lapses := a.node.lapses.Load()
		defer func() {
			if err != nil {
				a.node.failed(err)
			}
			a.node.checked.Store(lapses)
		}()
	}
	d, err := a.data(ctx)
	if err != nil {
		a.logger.ErrorContext(ctx, "configuration not reloaded; the previous one stays", slog.Any("error", err))
		return err
	}
	if err := a.loadMCP(ctx); err != nil {
		a.logger.ErrorContext(ctx, "MCP servers not reloaded; the previous ones stay", slog.Any("error", err))
		return err
	}
	// Nothing fails from here on, so that a failed reload changes nothing.
	a.prices.SetModels(d.Models)
	a.loadCatalog(ctx)
	cools, err := a.store.Cooldowns(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot read shared cooldowns", slog.Any("error", err))
	}
	quotas, err := a.store.Quotas(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot read quotas", slog.Any("error", err))
	}
	st := inference.Build(d, a.wire, a.clients.get)
	a.router.Apply(st)
	a.router.ApplyCooldowns(cools...)
	a.router.ApplyQuotas(quotas...)
	if a.node != nil {
		a.node.loaded(a.pendingRevision, st.Problems)
	}
	a.report(ctx, st)
	return nil
}

// loadMCP applies the MCP servers and grants.
func (a *runtime) loadMCP(ctx context.Context) error {
	if a.mcp == nil {
		return nil
	}
	servers, err := a.store.MCPServers(ctx)
	if err != nil {
		return err
	}
	grants, err := a.store.MCPGrants(ctx)
	if err != nil {
		return err
	}
	a.mcp.Apply(servers, grants)
	return nil
}

func (a *runtime) report(ctx context.Context, st *inference.State) {
	for _, p := range st.Problems {
		a.logger.WarnContext(ctx, "configuration problem", slog.String("problem", p))
	}
	for _, u := range a.router.Unpriced(time.Now()) {
		if u.Refused != inference.RefusedAll {
			continue // the request that is refused says so in the log
		}
		msg := "routed model has no price; keys under a budget and applications that charge for their usage cannot use it"
		if u.Partial {
			msg = "routed model has no full price; applications that charge for their usage cannot use it"
		}
		a.logger.WarnContext(ctx, msg,
			slog.String("route", u.Route), slog.String("provider", u.Provider), slog.String("model", u.Model))
	}
	a.logger.DebugContext(ctx, "configuration applied", slog.Int("routes", len(st.Routes())))
}

// refresh reloads the configuration in a trace of its own.
func (a *runtime) refresh(ctx context.Context) {
	ctx, span := a.tracer.Start(ctx, "config.reload", trace.WithNewRoot())
	defer span.End()
	if a.node != nil {
		// A reload that hangs would keep the next ones waiting.
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 30*time.Second)
		defer stop()
	}
	if err := a.reload(ctx); err != nil {
		span.SetStatus(codes.Error, err.Error())
	}
}

// loadCatalog reads the synced catalogs when they changed since the last
// load. A copy that cannot be read leaves the one in memory.
func (a *runtime) loadCatalog(ctx context.Context) {
	at, err := a.store.CatalogVersion(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot read the catalog version", slog.Any("error", err))
		return
	}
	if at.Equal(a.catalogAt) {
		return
	}
	ok := true
	if src, err := a.store.CatalogSource(ctx, catalog.ModelsDev); err == nil {
		info, err := catalog.DecodeInfo(src.Data)
		if err == nil {
			a.catalog.Set(info)
		} else {
			ok = false
			a.logger.WarnContext(ctx, "cannot read the models.dev catalog", slog.Any("error", err))
		}
	}
	if src, err := a.store.CatalogSource(ctx, catalog.LiteLLM); err == nil {
		entries, err := catalog.DecodeEntries(src.Data)
		if err == nil {
			err = a.prices.SetSynced(entries)
		}
		if err != nil {
			ok = false
			a.logger.WarnContext(ctx, "cannot read the LiteLLM catalog", slog.Any("error", err))
		}
	}
	if ok {
		a.catalogAt = at
	}
}

// syncCatalogs syncs the catalogs that are due.
func (a *runtime) syncCatalogs(ctx context.Context) error {
	reports, err := a.services.Routes.Sync(ctx, false)
	for _, r := range reports {
		if r.Error != "" {
			err = errors.Join(err, errors.New(r.Source+": "+r.Error))
		}
	}
	return err
}

// maintain creates the coming usage partitions, drops those past the
// retention, and sweeps expired shared state.
func (a *runtime) maintain(ctx context.Context) {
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
	if keep := a.cfg.MCP.LogRetention; keep > 0 {
		if _, err := a.store.SweepMCPCalls(ctx, time.Now().Add(-keep)); err != nil {
			a.logger.ErrorContext(ctx, "cannot delete old MCP calls", slog.Any("error", err))
		}
	}
	if err := a.store.SweepGateways(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep offline gateways", slog.Any("error", err))
	}
	if _, err := a.store.SweepCooldowns(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep cooldowns", slog.Any("error", err))
	}
	if err := a.store.SweepCredentialSlots(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep credential slots", slog.Any("error", err))
	}
	if err := a.store.SweepCallerSlots(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep caller slots", slog.Any("error", err))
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
	if _, err := a.counters.DeleteExpired(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot sweep rate counters", slog.Any("error", err))
	}
}

// listen reloads on each notification on the configuration channel, and
// once after each reconnect, until ctx ends.
func (a *runtime) listen(ctx context.Context) {
	dsn, err := persistence.DSN(a.cfg.Database)
	if err != nil {
		a.logger.Error("configuration notifications off", slog.Any("error", err))
		return
	}
	retry, failures := resil.Retry{Delay: time.Second, MaxDelay: time.Minute}, 0
	for {
		err := a.listenOnce(ctx, dsn, func() { failures = 0 })
		if ctx.Err() != nil {
			return
		}
		failures++
		a.logger.Warn("configuration notifications interrupted", slog.Any("error", err), slog.Duration("retry", retry.Backoff(failures)))
		if !retry.Wait(ctx, failures) {
			return
		}
	}
}

func (a *runtime) listenOnce(ctx context.Context, dsn string, connected func()) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(ctx)
	}()
	for _, ch := range []string{persistence.Channel, persistence.HealthChannel, persistence.QuotaChannel} {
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
		switch n.Channel {
		case persistence.QuotaChannel:
			if q, err := persistence.ParseQuota(n.Payload); err == nil {
				a.router.ApplyQuotas(q)
			}
		case persistence.HealthChannel:
			if c, err := persistence.ParseCooldown(n.Payload); err == nil {
				a.router.ApplyCooldowns(c)
			}
		default:
			a.refresh(ctx)
		}
	}
}
