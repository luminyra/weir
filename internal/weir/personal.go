package weir

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	wardsdk "github.com/luminyra/ward/sdk"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/adapter/ward"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/personal"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/cli"
	"github.com/luminyra/weir/internal/port/console"
	"github.com/luminyra/weir/internal/port/gateway"
)

// personalFlags are the local operator's choices for weir personal.
type personalFlags struct {
	port         int
	configFile   string
	importPool   string
	preview      bool
	quotaRefresh time.Duration
	accounts     []string
	models       []string
	plugins      []string
}

func parsePersonalFlags(args []string, env cli.Env) (personalFlags, error) {
	var f personalFlags
	fs := flag.NewFlagSet("weir personal", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	fs.IntVar(&f.port, "port", 8787, "loopback port")
	fs.StringVar(&f.importPool, "import-pool", "", "explicitly import a legacy pool JSON file on first start")
	fs.BoolVar(&f.preview, "preview", false, "preview the initial selection without saving it")
	fs.StringVar(&f.configFile, "config", "", "configuration file")
	fs.Func("account", "initial provider:profile selection, repeat to seed a pool", appendTo(&f.accounts))
	fs.DurationVar(&f.quotaRefresh, "quota-refresh", 5*time.Minute, "refresh subscription windows (0 disables polling)")
	fs.Func("model", "initial alias=provider/model (repeatable, defaults to codex=codex/default and claude=claude/sonnet)", appendTo(&f.models))
	fs.Func("plugin", "trusted OpenCode provider module FILE.mjs (repeatable)", appendTo(&f.plugins))
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	if f.quotaRefresh != 0 && f.quotaRefresh < time.Minute {
		return f, fmt.Errorf("%w: quota-refresh must be at least 1m or 0", cli.ErrUsage)
	}
	if fs.NArg() != 0 || env.Home == "" {
		return f, fmt.Errorf("%w: weir personal -h", cli.ErrUsage)
	}
	return f, nil
}

func appendTo(list *[]string) func(string) error {
	return func(s string) error { *list = append(*list, s); return nil }
}

// Personal is the composition root of personal mode: it serves a single
// user's subscription accounts on loopback, through the gateway and the
// private admin API, over a PostgreSQL workspace that this process holds
// until ctx ends. args are the arguments after weir personal.
func Personal(ctx context.Context, args []string, env cli.Env) (err error) {
	f, err := parsePersonalFlags(args, env)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := personal.CheckNode(ctx); err != nil {
		return err
	}
	if len(f.models) == 0 && len(f.plugins) > 0 && f.importPool != "" {
		return fmt.Errorf("%w: use -model alias=provider/model with -plugin", cli.ErrUsage)
	}
	seed, err := personal.SeedSelection(f.accounts, f.importPool)
	if err != nil {
		return err
	}
	var confArgs []string
	if f.configFile != "" {
		confArgs = []string{"-config", f.configFile}
	}
	cfg, err := config.Load(confArgs, env.Lookup, env.Stderr)
	if err != nil {
		return err
	}
	if cfg.Database.URL == "" {
		return errors.New("personal mode requires PostgreSQL, set WEIR_DATABASE_URL")
	}

	c := ioc.New()
	c.Supply(&cfg)
	registerPersonal(c)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	st, err := c.Resolve[*persistence.Store]()
	if err != nil {
		return err
	}
	if cfg.Migrate {
		if err := persistence.MigrateAll(ctx, st.DB(), st); err != nil {
			return err
		}
	}
	// Dial ward at start, so that a wrong address fails it.
	if _, err := c.Resolve[directory](); err != nil {
		return err
	}
	wire, err := c.Resolve[*provider.Wire]()
	if err != nil {
		return err
	}
	plugins, err := personal.LoadPlugins(ctx, f.plugins)
	if err != nil {
		return err
	}
	setup := personal.Setup{Store: st, Wire: wire, Home: env.Home, Models: f.models, Plugins: plugins, Seed: seed}
	keyPath := filepath.Join(env.Home, ".weir", "personal.key")
	if f.preview {
		return personal.Preview(ctx, setup, keyPath, env.Stdout)
	}
	return servePersonal(ctx, c, setup, f, keyPath, env)
}

// servePersonal holds the workspace and serves it on the loopback port.
func servePersonal(ctx context.Context, c *ioc.Container, setup personal.Setup, f personalFlags, keyPath string, env cli.Env) error {
	workspace, err := c.Need[*persistence.Store]().LockExecutor(ctx)
	if err != nil {
		return err
	}
	defer workspace.Close()
	key, err := personal.LoadKey(keyPath)
	if err != nil {
		return err
	}
	// Bind before opening the pool: the control token is named after the
	// port, which -port 0 leaves to the system.
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", f.port))
	if err != nil {
		return err
	}
	defer l.Close()
	gw, err := c.Resolve[*gateway.Gateway]()
	if err != nil {
		return err
	}
	pool, err := personal.Open(ctx, setup, personal.Options{
		Gateway: gw, Key: key, Port: l.Addr().(*net.TCPAddr).Port, PollOnAdd: f.quotaRefresh > 0,
	})
	if err != nil {
		return err
	}
	defer pool.Close()
	services, err := c.Resolve[*compose.Services]()
	if err != nil {
		return err
	}
	api := admin.New(admin.Options{Services: services.Admin(), Auth: gw, Private: &admin.PrivateControl{
		Authorize: pool.Authorized, Owner: pool.Owner(), BootstrapKey: key.ID,
	}})

	models := pool.Models()
	service := srv.New(srv.Config{OnEvent: func(e srv.Event) {
		if e.Kind == srv.EventReady {
			fmt.Fprintf(env.Stderr, "Weir personal http://%s/v1  key file %s  models %s\n", l.Addr(), keyPath, strings.Join(models, ", "))
			// The control key rides in the fragment, which the browser
			// keeps to itself; the console drops it from the address bar.
			fmt.Fprintf(env.Stderr, "Console http://%s%s#key=%s\n", l.Addr(), console.Prefix, pool.ControlKey())
		}
	}})
	endpoint := srv.HTTP(l.Addr().String(), &http.Server{
		Handler:           personalHandler(pool, api, workspace, service.ReadyHandler()),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute,
	}).Bind(boundListener{l})
	service.Add(srv.Worker("usage", c.Need[*persistence.UsageWriter]().Run))
	service.Add(srv.Serve("personal", endpoint))
	if f.quotaRefresh > 0 {
		pool.Refresh(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var scheduler tick.Scheduler
		scheduler.Add(tick.Job{Name: "subscription-quotas", Schedule: tick.Every(f.quotaRefresh), Overlap: tick.Skip,
			Run: func(ctx context.Context) error { pool.Refresh(ctx); return ctx.Err() },
		})
		// Cancel reads immediately so they don't use the HTTP drain budget.
		service.Add(srv.Hook("quotas", scheduler.Start, func(context.Context) error { return scheduler.Close() }))
	}
	return service.Run(ctx)
}

// registerPersonal adds what personal mode is built from to c: the
// workspace, the usage writer, ward when it checks applications, and the
// gateway with the services bound to it.
func registerPersonal(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		db, err := cask.Open("pgx", c.Need[*config.Config]().Database, cask.Config{Dialect: cask.Postgres})
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		return db, nil
	})
	// Personal mode reads no provider credential, so it needs no keyring.
	c.Provide(func(c *ioc.Container) (*persistence.Store, error) {
		return persistence.New(c.Need[*cask.DB](), nil), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.UsageWriter, error) {
		return persistence.NewUsageWriter(c.Need[*persistence.Store](), persistence.UsageWriterConfig{}), nil
	})
	c.Provide(func(c *ioc.Container) (directory, error) {
		w := c.Need[*config.Config]().Ward
		if w.Address == "" {
			return directory{}, nil
		}
		d, err := ward.Dial(w.Issuer, wardsdk.ClientConfig{Address: w.Address, SecretKeys: w.SecretKeys, Insecure: w.Insecure})
		if err != nil {
			return directory{}, fmt.Errorf("ward: %w", err)
		}
		return directory{d}, nil
	})
	c.Provide(func(*ioc.Container) (*provider.Wire, error) { return provider.NewWire(), nil })
	// The pool publishes its snapshot on the gateway once it is open.
	c.Provide(func(c *ioc.Container) (*gateway.Gateway, error) {
		wire := c.Need[*provider.Wire]()
		r, err := inference.NewRouter(inference.Build(inference.Data{}, wire, nil), inference.RouterOptions{Quota: quota.Reader{}})
		if err != nil {
			return nil, err
		}
		return gateway.New(r, personal.GatewayOptions(gateway.Options{
			Keys: c.Need[*persistence.Store](), Recorder: c.Need[*persistence.UsageWriter](), Wire: wire,
		}))
	})
	c.Provide(func(c *ioc.Container) (*compose.Services, error) {
		deps := compose.Deps{Store: c.Need[*persistence.Store]()}
		if d := c.Need[directory](); d.Directory != nil {
			deps.Wards = d.Directory
		}
		return compose.NewServices(deps).Bind(c.Need[*gateway.Gateway](), nil), nil
	})
}

// personalHandler serves the probes, and the pool and the private admin
// API while this process holds the workspace.
func personalHandler(pool *personal.Server, api http.Handler, workspace *persistence.Executor, ready http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /livez", srv.LiveHandler())
	mountConsole(mux, console.Personal)
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !workspace.Active(r.Context()) {
			http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
			return
		}
		ready.ServeHTTP(w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !workspace.Active(r.Context()):
			http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
		case strings.HasPrefix(r.URL.Path, admin.Prefix):
			api.ServeHTTP(w, r)
		default:
			pool.ServeHTTP(w, r)
		}
	})
	return mux
}

// boundListener hands srv a listener bound before the pool opened; srv
// takes it over and drains its streams at shutdown.
type boundListener struct{ net.Listener }

func (l boundListener) Listen(context.Context, string, string) (net.Listener, error) {
	return l.Listener, nil
}
