// Package personal serves a single user's subscription accounts through
// Weir's ordinary gateway. Only the local operator can select executable
// plugins. Neither the admin API nor a request may supply a module path.
package personal

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/seal"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/adapter/ward"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/port/cli"
	"github.com/luminyra/weir/internal/port/gateway"
)

// Persist the personal API key separately from the CLI and plugin logins.
func keyFile(path string) (seal.APIKey, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return seal.APIKey{}, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		raw, record, e := seal.GenerateAPIKey(gateway.KeyPrefix)
		if e == nil {
			_, e = fmt.Fprintln(f, raw)
		}
		return record, errors.Join(e, f.Close())
	}
	if !errors.Is(err, os.ErrExist) {
		return seal.APIKey{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return seal.APIKey{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return seal.APIKey{}, fmt.Errorf("expected a private key file (0600) at %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return seal.APIKey{}, err
	}
	raw := strings.TrimSpace(string(data))
	parts := strings.Split(raw, "_")
	if len(parts) != 3 || parts[0] != gateway.KeyPrefix {
		return seal.APIKey{}, errors.New("invalid personal key file")
	}
	record := seal.APIKey{Subject: "local", ID: parts[1], Hash: seal.HashAPIKey(raw)}
	v, err := seal.NewAPIKeyVerifier(seal.APIKeyConfig{Prefix: gateway.KeyPrefix, Store: seal.StaticAPIKeys(record)})
	if err != nil {
		return seal.APIKey{}, err
	}
	if _, err = v.Verify(context.Background(), raw); err != nil {
		return seal.APIKey{}, errors.New("invalid personal key file")
	}
	return record, nil
}

// wire reaches the personal providers, through their workers' transport.
var wire = provider.NewWire()

// newGateway returns a gateway serving st.
func newGateway(st *inference.State, o gateway.Options) (*gateway.Gateway, error) {
	r, err := inference.NewRouter(st, inference.RouterOptions{Quota: quota.Reader{}})
	if err != nil {
		return nil, err
	}
	o.LocalDiagnostics = true
	o.Wire = wire
	return gateway.New(r, o)
}

func snapshot(member access.Member, models []string, plugins map[string][]*plugin) (*inference.State, transport, error) {
	active := transport{}
	modelIDs := map[string]int{}
	d := inference.Data{Accounts: map[string]string{}, Members: []access.Member{member}}
	seen := map[string]bool{}
	routes := map[string]bool{}
	for _, spec := range models {
		alias, ref, ok := strings.Cut(spec, "=")
		id, model, found := strings.Cut(ref, "/")
		pool, known := plugins[id]
		if !ok || !found || !known || model == "" || strings.HasPrefix(model, "-") || strings.ContainsAny(model, " \n\r\t\x00") {
			return nil, nil, fmt.Errorf("expected alias=provider/model with a loaded provider, got %q", spec)
		}
		if routes[strings.ToLower(alias)] {
			return nil, nil, fmt.Errorf("duplicate alias %q", alias)
		}
		routes[strings.ToLower(alias)] = true
		rt := routing.Route{ID: uuid.NewV7(), Name: alias, CreatedAt: time.Now(), Strategy: routing.StrategyQuota}

		if modelIDs[ref] == 0 {
			modelIDs[ref] = len(modelIDs) + 1
		}
		for _, p := range pool {
			// Give each profile a distinct health, cooldown and quota record.
			name := fmt.Sprintf("%s.%s.%d", id, p.profile, modelIDs[ref])
			if active[name] == nil {
				prov := upstream.Provider{ID: p.providerID(model), Name: name, Endpoints: map[string]string{p.dialect: "https://" + name + ".invalid"}}
				if err := prov.Validate(); err != nil {
					return nil, nil, err
				}
				active[name] = p
				d.Accounts[name] = id + ":" + p.profile
				d.Providers = append(d.Providers, prov)
			}
			rt.Targets = append(rt.Targets, routing.Target{Provider: name, Model: model})
		}
		seen[id] = true
		// Validate the alias even when its last profile has been removed.
		// A route without real targets stays out of the published state.
		if len(pool) == 0 {
			rt.Targets = []routing.Target{{Provider: id, Model: model}}
		}
		if err := rt.Validate(); err != nil {
			return nil, nil, err
		}
		if len(pool) > 0 {
			d.Routes = append(d.Routes, rt)
		}
	}
	for id := range plugins {
		if !seen[id] && (id != "codex" && id != "claude" || len(plugins[id]) != 1 || plugins[id][0].profile != defaultProfile) {
			return nil, nil, fmt.Errorf("plugin %q has no route, add -model alias=%s/model", id, id)
		}
	}
	st := inference.Build(d, wire, func(string) (*http.Client, error) {
		return &http.Client{Transport: active, Timeout: 10 * time.Minute}, nil
	})
	if len(st.Problems) > 0 {
		return nil, nil, errors.New(strings.Join(st.Problems, ", "))
	}
	return st, active, nil
}

// Serve starts the loopback-only gateway. It uses a private PostgreSQL workspace.
func Serve(ctx context.Context, args []string, env cli.Env) error {
	fs := flag.NewFlagSet("weir personal", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	port := fs.Int("port", 8787, "loopback port")
	var models, files, refs []string
	legacy := fs.String("import-pool", "", "explicitly import a legacy pool JSON file on first start")
	preview := fs.Bool("preview", false, "preview the initial selection without saving it")
	configFile := fs.String("config", "", "configuration file")
	fs.Func("account", "initial provider:profile selection, repeat to seed a pool", func(s string) error { refs = append(refs, s); return nil })
	interval := fs.Duration("quota-refresh", 5*time.Minute, "refresh subscription windows (0 disables polling)")
	fs.Func("model", "initial alias=provider/model (repeatable, defaults to codex=codex/default and claude=claude/sonnet)", func(s string) error { models = append(models, s); return nil })
	fs.Func("plugin", "trusted OpenCode provider module FILE.mjs (repeatable)", func(s string) error { files = append(files, s); return nil })
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *interval != 0 && *interval < time.Minute {
		return fmt.Errorf("%w: quota-refresh must be at least 1m or 0", cli.ErrUsage)
	}
	if fs.NArg() != 0 || env.Home == "" {
		return fmt.Errorf("%w: weir personal -h", cli.ErrUsage)
	}
	node := exec.CommandContext(ctx, "node", "-e", "process.exit(parseInt(process.versions.node) >= 22 ? 0 : 1)")
	node.Env = environment()
	if err := node.Run(); err != nil {
		return errors.New("weir personal requires Node.js 22 or newer")
	}
	if len(models) == 0 && len(files) > 0 && *legacy != "" {
		return fmt.Errorf("%w: use -model alias=provider/model with -plugin", cli.ErrUsage)
	}
	seed, err := seedSelection(refs, *legacy)
	if err != nil {
		return err
	}
	var confArgs []string
	if *configFile != "" {
		confArgs = []string{"-config", *configFile}
	}
	cfg, err := config.Load(confArgs, env.Lookup, env.Stderr)
	if err != nil {
		return err
	}
	if cfg.Database.URL == "" {
		return errors.New("personal mode requires PostgreSQL, set WEIR_DATABASE_URL")
	}
	db, st, err := persistence.Open(cfg.Database, nil, nil)
	if err != nil {
		return err
	}
	defer db.Close()
	if cfg.Migrate {
		if err := persistence.MigrateAll(ctx, db, st); err != nil {
			return err
		}
	}
	writer := persistence.NewUsageWriter(st, persistence.UsageWriterConfig{})
	boot := startup{st: st, seed: seed, recorder: writer}
	if w := cfg.Ward; w.Address != "" {
		d, err := ward.Dial(w.Issuer, wardsdk.ClientConfig{Address: w.Address, SecretKeys: w.SecretKeys, Insecure: w.Insecure})
		if err != nil {
			return fmt.Errorf("ward: %w", err)
		}
		defer d.Close()
		boot.wards = d
	}
	plugins := map[string]*plugin{"codex": newPlugin("codex", "openai"), "claude": newPlugin("claude", "openai")}
	for _, file := range files {
		id, p, err := inspect(ctx, file)
		if err != nil {
			return err
		}
		if plugins[id] != nil {
			return fmt.Errorf("duplicate plugin %q", id)
		}
		plugins[id] = p
	}
	path := filepath.Join(env.Home, ".weir", "personal.key")
	if *preview {
		boot.preview = env.Stdout
		var key access.Key
		if _, err := os.Lstat(path); err == nil {
			rec, err := keyFile(path)
			if err != nil {
				return err
			}
			key.ID, key.Hash = rec.ID, rec.Hash
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_, _, err := boot.prepare(ctx, env.Home, key, models, plugins)
		return err
	}
	executor, err := st.LockExecutor(ctx)
	if err != nil {
		return err
	}
	defer executor.Close()
	key, err := keyFile(path)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	defer l.Close()
	m, err := openManager(ctx, boot, env.Home, l.Addr().(*net.TCPAddr).Port, key, models, plugins, *interval > 0)
	if err != nil {
		return err
	}
	defer m.close()
	m.executor = executor
	startupModels := m.models
	service := srv.New(srv.Config{OnEvent: func(e srv.Event) {
		if e.Kind == srv.EventReady {
			fmt.Fprintf(env.Stderr, "Weir personal http://%s/v1  key file %s  models %s\n", l.Addr(), path, strings.Join(startupModels, ", "))
		}
	}})
	mux := http.NewServeMux()
	mux.Handle("GET /livez", srv.LiveHandler())
	ready := service.ReadyHandler()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !executor.Active(r.Context()) {
			http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
			return
		}
		ready.ServeHTTP(w, r)
	})
	mux.Handle("/", m)
	endpoint := srv.HTTP(l.Addr().String(), &http.Server{
		Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute,
	}).Bind(boundListener{l})
	service.Add(srv.Worker("usage", writer.Run))
	service.Add(srv.Serve("personal", endpoint))
	if *interval > 0 {
		m.refresh(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var scheduler tick.Scheduler
		scheduler.Add(tick.Job{Name: "subscription-quotas", Schedule: tick.Every(*interval), Overlap: tick.Skip,
			Run: func(ctx context.Context) error { m.refresh(ctx); return ctx.Err() },
		})
		// Cancel reads immediately so they don't use the HTTP drain budget.
		service.Add(srv.Hook("quotas", scheduler.Start, func(context.Context) error { return scheduler.Close() }))
	}
	return service.Run(ctx)
}

// Resolve -port 0 before loading the pool and its per-port control key.
// srv takes over the already bound listener and drains streams at shutdown.
type boundListener struct{ net.Listener }

func (l boundListener) Listen(context.Context, string, string) (net.Listener, error) {
	return l.Listener, nil
}
