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

	"github.com/luminyra/seal"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/core"
	"github.com/luminyra/weir/internal/port/cli"
	"github.com/luminyra/weir/internal/port/gateway"
)

func (k localKey) Access(ctx context.Context, id string) (gateway.Principal, error) {
	key, err := k.Key(ctx, id)
	return gateway.Principal{Key: &key, Member: core.Member{ID: key.MemberID, Name: "local", Role: core.RoleMember}, Application: app.Application{Allowed: []string{"*"}}}, err
}

type localKey struct{ key core.Key }

func (k localKey) Key(_ context.Context, id string) (core.Key, error) {
	if k.key.ID != id {
		return core.Key{}, core.ErrNotFound
	}
	return k.key, nil
}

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

func build(key seal.APIKey, models []string, plugins map[string][]*plugin) (*server, error) {
	active := transport{}
	attempts := 1
	modelIDs := map[string]int{}
	member := core.Member{ID: uuid.NewV7(), Name: "local", Role: core.RoleMember}
	d := gateway.Data{Members: []core.Member{member}}
	seen := map[string]bool{}
	routes := map[string]bool{}
	for _, spec := range models {
		alias, ref, ok := strings.Cut(spec, "=")
		id, model, found := strings.Cut(ref, "/")
		pool := plugins[id]
		if !ok || !found || len(pool) == 0 || model == "" || strings.HasPrefix(model, "-") || strings.ContainsAny(model, " \n\r\t\x00") {
			return nil, fmt.Errorf("expected alias=provider/model with a loaded provider, got %q", spec)
		}
		if routes[strings.ToLower(alias)] {
			return nil, fmt.Errorf("duplicate alias %q", alias)
		}
		routes[strings.ToLower(alias)] = true
		rt := core.Route{ID: uuid.NewV7(), Name: alias, CreatedAt: time.Now(), Strategy: core.StrategyQuota}
		attempts = max(attempts, len(pool))
		if modelIDs[ref] == 0 {
			modelIDs[ref] = len(modelIDs) + 1
		}
		for _, p := range pool {
			// Give each profile a distinct health, cooldown and quota record.
			name := fmt.Sprintf("%s.%s.%d", id, p.profile, modelIDs[ref])
			if active[name] == nil {
				prov := core.Provider{ID: uuid.NewV7(), Name: name, Endpoints: map[string]string{p.dialect: "https://" + name + ".invalid"}}
				if err := prov.Validate(); err != nil {
					return nil, err
				}
				active[name] = p
				d.Providers = append(d.Providers, prov)
			}
			rt.Targets = append(rt.Targets, core.Target{Provider: name, Model: model})
		}
		seen[id] = true
		if err := rt.Validate(); err != nil {
			return nil, err
		}
		d.Routes = append(d.Routes, rt)
	}
	for id := range plugins {
		if !seen[id] && (id != "codex" && id != "claude" || len(plugins[id]) > 1 || plugins[id][0].profile != defaultProfile) {
			return nil, fmt.Errorf("plugin %q has no route, add -model alias=%s/model", id, id)
		}
	}
	st := gateway.Build(d, func(string) (*http.Client, error) {
		return &http.Client{Transport: active, Timeout: 10 * time.Minute}, nil
	})
	if len(st.Problems) > 0 {
		return nil, errors.New(strings.Join(st.Problems, ", "))
	}
	g, err := gateway.New(st, gateway.Options{Keys: localKey{core.Key{ID: key.ID, Hash: key.Hash, MemberID: member.ID}}, MaxAttempts: attempts, Version: "personal"})
	if err != nil {
		return nil, err
	}
	return newServer(g, active), nil
}

// Serve starts the loopback-only gateway. No PostgreSQL or admin API.
func Serve(ctx context.Context, args []string, env cli.Env) error {
	fs := flag.NewFlagSet("weir personal", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	port := fs.Int("port", 8787, "loopback port")
	var models, files, refs []string
	fs.Func("account", "provider:profile to mount (repeat to pool, replaces this provider’s default)", func(s string) error { refs = append(refs, s); return nil })
	interval := fs.Duration("quota-refresh", 5*time.Minute, "refresh subscription windows (0 disables polling)")
	fs.Func("model", "alias=provider/model (repeatable, defaults to codex=codex/default and claude=claude/sonnet)", func(s string) error { models = append(models, s); return nil })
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
	if len(models) == 0 && len(files) > 0 {
		return fmt.Errorf("%w: use -model alias=provider/model with -plugin", cli.ErrUsage)
	}
	if len(models) == 0 {
		models = []string{"codex=codex/default", "claude=claude/sonnet"}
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
	mounted, err := pools(env.Home, plugins, refs)
	if err != nil {
		return err
	}
	path := filepath.Join(env.Home, ".weir", "personal.key")
	key, err := keyFile(path)
	if err != nil {
		return err
	}
	g, err := build(key, models, mounted)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if *interval > 0 {
		g.refresh(ctx)
		go g.poll(ctx, *interval)
	}
	srv := &http.Server{Handler: g, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute, BaseContext: func(net.Listener) context.Context { return ctx }}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	fmt.Fprintf(env.Stderr, "Weir personal http://%s/v1  key file %s  models %s\n", l.Addr(), path, strings.Join(models, ", "))
	err = srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
