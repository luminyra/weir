package weir

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/disc"
	"github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/srv"
	"github.com/luminyra/toll/budget"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/luminyra/weir/internal/adapter/alerts"
	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/catalog/presets"
	"github.com/luminyra/weir/internal/adapter/mcpclient"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/ward"
	appmcp "github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/spend"
)

// tracker enforces budgets; its Tracker is nil when budgets are off.
type tracker struct{ *budget.Tracker }

func (t tracker) Close() error {
	if t.Tracker == nil {
		return nil
	}
	return t.Tracker.Close()
}

// scopedStore keeps only checked windows for end-user resource budgets.
// Toll also charges an hourly history for reports that never expires.
// Reports on these high-cardinality subjects use the usage log instead.
type scopedStore struct{ budget.Store }

func (s scopedStore) Reserve(ctx context.Context, r budget.Reservation) (budget.ReserveResult, *budget.Refusal, error) {
	r.Charge = slices.DeleteFunc(r.Charge, func(c budget.Counter) bool {
		return spend.IsResource(c.Subject) && !slices.Contains(r.Reserve, c)
	})
	return s.Store.Reserve(ctx, r)
}

// budgetStore returns toll's store on db, whose statements are traced and
// measured as cask's are: under the span of their request or job, and so
// sampled with it.
func budgetStore(db *cask.DB, ins *telemetry.Instruments) (budget.Store, error) {
	s, err := budget.NewPostgresStore(db.Pool())
	if err != nil {
		return nil, err
	}
	hook := otelcask.Hook(ins)
	return scopedStore{s.WithHook(func(ctx context.Context, st budget.SQLStatement) (context.Context, func(error)) {
		return hook(ctx, cask.Statement{System: "postgresql", Op: st.Op, Table: st.Table, SQL: st.SQL})
	})}, nil
}

// notifier sends alerts; its Notifier is nil when alerts are off.
type notifier struct{ *alerts.Notifier }

// directory checks ward apps; its Directory is nil without ward.address.
type directory struct{ *ward.Directory }

func (d directory) Close() error {
	if d.Directory == nil {
		return nil
	}
	return d.Directory.Close()
}

// natsConn is the NATS connection, opened only when something uses NATS.
// The container closes it after everything that uses it.
type natsConn struct{ *natsgo.Conn }

func (c natsConn) Close() error { c.Conn.Close(); return nil }

// verifier checks ward access tokens; its Verifier is nil without ward.
type verifier struct{ *ward.Verifier }

// instance names this process to the leases it holds.
type instance string

// mcpCatalog keeps the tools of the MCP servers; its Catalog is nil when
// the MCP gateway is off.
type mcpCatalog struct{ *appmcp.Catalog }

// ledgerDB are the connections of the usage ledger, apart from the others:
// usage that is slow to store must not take theirs.
type ledgerDB struct{ *cask.DB }

func registerAdapters(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*telemetry.Instruments, error) {
		cfg := c.Need[*config.Config]()
		tc := cfg.Telemetry
		// The internal listener serves /metrics, so the metrics are kept for it.
		tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
		ins, err := telemetry.Setup(context.Background(), tc, telemetry.WithService("weir", c.Need[Options]().Version),
			telemetry.WithErrorLogger(c.Need[*slog.Logger]()))
		if err != nil {
			return nil, fmt.Errorf("telemetry: %w", err)
		}
		return ins, nil
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		cfg := c.Need[*config.Config]()
		db, err := cask.Open(postgres.Driver, cfg.Database, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(c.Need[*telemetry.Instruments]())})
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("database: %w", err))
		}
		return db, nil
	})
	c.Provide(func(c *ioc.Container) (ledgerDB, error) {
		cfg := c.Need[*config.Config]()
		pool := cfg.Database
		// One more, for the ledger to renew the requests under way however
		// many are being stored.
		pool.MaxOpenConns = cmp.Or(cfg.Usage.DurableConnections, persistence.DefaultLedgerConcurrency) + 1
		pool.MaxIdleConns = min(pool.MaxIdleConns, pool.MaxOpenConns)
		db, err := cask.Open(postgres.Driver, pool, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(c.Need[*telemetry.Instruments]())})
		if err != nil {
			return ledgerDB{}, srv.UsageError(fmt.Errorf("database: %w", err))
		}
		return ledgerDB{db}, nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.Store, error) {
		keys, err := c.Need[*config.Config]().Secrets.Keyring()
		if err != nil {
			return nil, srv.UsageError(err)
		}
		return persistence.New(c.Need[*cask.DB](), keys), nil
	})
	c.Provide(func(c *ioc.Container) (tracker, error) {
		cfg := c.Need[*config.Config]()
		if cfg.Budgets.Disabled {
			return tracker{}, nil
		}
		bs, err := budgetStore(c.Need[*cask.DB](), c.Need[*telemetry.Instruments]())
		if err != nil {
			return tracker{}, err
		}
		loc, _ := cfg.Budgets.Location() // validated
		// The budgets.sweep job sweeps, so that a sweep is one trace.
		t, err := budget.New(bs, budget.Config{Location: loc, HoldTTL: cfg.Budgets.HoldTTL, SweepInterval: -1, Logger: c.Need[*slog.Logger]()})
		return tracker{t}, err
	})
	c.Provide(func(c *ioc.Container) (notifier, error) {
		cfg := c.Need[*config.Config]()
		if !cfg.Alerts.Enabled {
			return notifier{}, nil
		}
		var static []alert.Endpoint
		for _, e := range cfg.Alerts.Endpoints {
			if e.Enabled {
				static = append(static, e.Endpoint())
			}
		}
		db := c.Need[*cask.DB]()
		n, err := alerts.New(db.Pool(), c.Need[*persistence.Store](), alerts.Config{
			Static: static, AllowPrivateNetworks: cfg.Alerts.AllowPrivateNetworks, TxOf: db.TxOf,
			Logger: c.Need[*slog.Logger](), Telemetry: c.Need[*telemetry.Instruments](),
		})
		return notifier{n}, err
	})
	c.Provide(func(c *ioc.Container) (*otelresil.Metrics, error) {
		return otelresil.New(c.Need[*telemetry.Instruments]()), nil
	})
	c.Provide(func(c *ioc.Container) (*resil.SQLCounterStore, error) {
		return resil.NewSQLCounterStore(c.Need[*cask.DB]().Pool(), persistence.CounterTable)
	})
	c.Provide(func(c *ioc.Container) (*persistence.UsageWriter, error) {
		cfg, ins := c.Need[*config.Config]().Usage, c.Need[*telemetry.Instruments]()
		return persistence.NewUsageWriter(c.Need[*persistence.Store](), persistence.UsageWriterConfig{Buffer: cfg.Buffer, Batch: cfg.Batch, Interval: cfg.Interval,
			Logger: c.Need[*slog.Logger](), TracerProvider: ins.TracerProvider()}), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.UsageLedger, error) {
		return persistence.NewUsageLedger(persistence.New(c.Need[ledgerDB]().DB, nil), persistence.UsageLedgerConfig{
			Concurrency: c.Need[*config.Config]().Usage.DurableConnections, Logger: c.Need[*slog.Logger]()}), nil
	})
	c.Provide(func(c *ioc.Container) (mcpCatalog, error) {
		cfg, ins, logger := c.Need[*config.Config]().MCP, c.Need[*telemetry.Instruments](), c.Need[*slog.Logger]()
		if !cfg.Enabled {
			return mcpCatalog{}, nil
		}
		client, err := mcpclient.New(mcpclient.Config{Version: c.Need[Options]().Version, MaxResultBytes: cfg.MaxResultBytes,
			AllowPrivateNetworks: cfg.AllowPrivateNetworks,
			Wrap: func(rt http.RoundTripper) http.RoundTripper {
				return ins.HTTPTransport(rt, telemetry.WithRedactedPath())
			}})
		if err != nil {
			return mcpCatalog{}, err
		}
		return mcpCatalog{appmcp.NewCatalog(appmcp.CatalogConfig{Client: client, TTL: cfg.ToolsTTL, Timeout: cfg.Timeout, Logger: logger})}, nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.CallWriter, error) {
		return persistence.NewCallWriter(c.Need[*persistence.Store](), c.Need[*slog.Logger]()), nil
	})
	c.Provide(func(c *ioc.Container) (*pricing.Prices, error) {
		prices := pricing.New()
		return prices, loadPrices(prices, c.Need[*config.Config]().Pricing, c.Need[*slog.Logger]())
	})
	c.Provide(func(*ioc.Container) (*catalog.Catalog, error) {
		// The presets' metadata does not depend on the yuan rate.
		models, err := presets.Load(0)
		if err != nil {
			return nil, err
		}
		cat := &catalog.Catalog{}
		cat.SetPresets(presets.Info(models))
		return cat, nil
	})
	c.Provide(func(*ioc.Container) (*provider.Wire, error) { return provider.NewWire(), nil })
	c.Provide(func(c *ioc.Container) (*catalog.Syncer, error) {
		return newSyncer(c.Need[*config.Config]().Catalog, c.Need[*persistence.Store](), c.Need[*telemetry.Instruments](), c.Need[*otelresil.Metrics]()), nil
	})
	c.Provide(func(c *ioc.Container) (*clients, error) {
		return newClients(c.Need[*config.Config]().Gateway, c.Need[*telemetry.Instruments]()), nil
	})
	c.Provide(func(*ioc.Container) (instance, error) { return instance(uuid.NewV7().String()), nil })

	c.Provide(func(c *ioc.Container) (natsConn, error) {
		e := c.Need[*config.Config]().Ward.Events
		// The gateway serves on without NATS, so it does not wait for it.
		nc, err := dovenats.Connect(dovenats.Connection{URL: e.URL, CredsFile: e.CredsFile},
			dovenats.ConnectOptions{Name: "weir", Logger: c.Need[*slog.Logger](), Retry: true})
		if err != nil {
			return natsConn{}, srv.UsageError(fmt.Errorf("ward.events: nats: %w", err))
		}
		return natsConn{nc}, nil
	})
	c.Provide(func(c *ioc.Container) (jetstream.JetStream, error) { return jetstream.New(c.Need[natsConn]().Conn) })

	// ward, when it signs members in.
	c.Provide(func(c *ioc.Container) (verifier, error) {
		cfg := c.Need[*config.Config]().Ward
		if !cfg.Enabled() {
			return verifier{}, nil
		}
		jwks := cfg.JWKS
		if id := c.Need[membership]().identity; id != nil {
			// ward's keys come from ward itself, over mutual TLS.
			jwks.Client = id.HTTPClient("ward")
		}
		v, err := ward.NewVerifier(wardsdk.VerifierConfig{Issuer: cfg.Issuer, Apps: cfg.Apps, JWKSURL: cfg.JWKSURL, JWKS: jwks, Leeway: cfg.Leeway})
		if err != nil {
			return verifier{}, srv.UsageError(fmt.Errorf("ward: %w", err))
		}
		return verifier{v}, nil
	})
	c.Provide(func(c *ioc.Container) (membership, error) {
		cfg, logger := c.Need[*config.Config](), c.Need[*slog.Logger]()
		d, a, err := consul.Join(cfg.Discovery, "weir", nil, logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("discovery: %w", err))
		}
		id, err := workload.New(cfg.Identity, "weir", logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		return membership{discoverer: d, announcer: a, identity: id}, nil
	})
	c.Provide(func(c *ioc.Container) (directory, error) {
		cfg := c.Need[*config.Config]().Ward
		if cfg.Address == "" {
			return directory{}, nil
		}
		opts := oteltrans.Client(c.Need[*telemetry.Instruments](), oteltrans.ClientConfig{
			Name: "ward", Discoverer: c.Need[membership]().discoverer, Metrics: c.Need[*otelresil.Metrics](),
			Identity: c.Need[membership]().identity,
		})
		d, err := ward.Connect(cfg.Issuer, wardsdk.ClientConfig{Address: cfg.Address, SecretKeys: cfg.SecretKeys, Insecure: cfg.Insecure}, opts,
			&apps.Directory{URL: wardHTTP(cfg), Client: wardClient(c.Need[membership]().identity), Timeout: 2500 * time.Millisecond})
		if err != nil {
			return directory{}, srv.UsageError(fmt.Errorf("ward: %w", err))
		}
		return directory{d}, nil
	})
}

// leases claims and releases a lease of this instance's.
type leases struct {
	st       *persistence.Store
	name     string
	instance instance
}

func (l leases) claim(ctx context.Context, ttl time.Duration) (bool, error) {
	return l.st.ClaimLease(ctx, l.name, string(l.instance), ttl)
}

func (l leases) release(ctx context.Context) error {
	return l.st.ReleaseLease(ctx, l.name, string(l.instance))
}

// membership is weir's place among the services: the discoverer of the
// disc:/// addresses it calls, and the announcer of its own, each nil
// without discovery, and its identity, nil without one.
type membership struct {
	discoverer disc.Discoverer
	announcer  *disc.Announcer
	identity   *workload.Identity
}
