// Package personal pools a single user's subscription accounts behind
// Weir's ordinary gateway. It runs the CLI and plugin workers, keeps the
// pool of mounted accounts, reads their quotas and serves the local
// operator's control of the pool; the composition root in internal/weir
// builds the gateway, the admin API and the process around it. Only the
// local operator can select executable plugins. Neither the admin API nor
// a request may supply a module path.
package personal

import (
	"context"
	"encoding/json/v2"
	"io"
	"math"
	"net/http"
	"sync"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/application/inference"
	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/pool"
	"github.com/luminyra/weir/internal/port/gateway"
)

// Store keeps the pool of the private workspace and the last quota
// reading of each account. *persistence.Store implements it.
type Store interface {
	poolapp.Repository
	poolapp.Quotas
}

// Setup is what a pool starts from: the workspace and the local
// operator's choices on the command line.
type Setup struct {
	Store Store
	// Wire resolves the endpoints of the providers in a snapshot.
	Wire inference.Resolver
	// Home holds the profiles, the plugin logins and the control token.
	Home string
	// Models are the initial aliases, alias=provider/model; empty keeps
	// the stored ones or the defaults.
	Models  []string
	Plugins Plugins
	// Seed is the initial selection of an empty workspace.
	Seed pool.Selection
}

// Options are what a running server needs besides its [Setup].
type Options struct {
	// Gateway serves the pool. The server replaces its snapshot on every
	// change; build it with [GatewayOptions].
	Gateway *gateway.Gateway
	// Key is the personal API key, which owns the workspace.
	Key seal.APIKey
	// Port names the control token file, so that the CLI finds the
	// server it addresses.
	Port int
	// PollOnAdd reads the quota of an account as it is mounted.
	PollOnAdd bool
}

// GatewayOptions adapts o to a pool, whose size changes at runtime: the
// gateway excludes tried targets and still enforces its retry budget, and
// passes on the workers' sign-in instructions.
func GatewayOptions(o gateway.Options) gateway.Options {
	o.MaxAttempts = math.MaxInt
	o.LocalDiagnostics = true
	o.Version = "personal"
	return o
}

// Server serves a pool on the gateway: the model APIs, the accounts'
// quotas, and the local operator's control of the accounts and aliases.
type Server struct {
	gw       *gateway.Gateway
	wire     inference.Resolver
	commands poolapp.Commands
	control  *controlToken // nil refuses every control request
	workers  *workers
	readings *readings
	// bootstrapKey is the only key that reads the quotas; empty allows
	// every key.
	bootstrapKey string
	pollOnAdd    bool

	edit       sync.Mutex   // serializes changes of the pool
	mu         sync.RWMutex // guards pool and its accounts' reports
	pool       published
	refreshing sync.Mutex
}

// published is the selection served: as saved, as mounted on workers, and
// the subscriptions that serve its routes.
type published struct {
	state    poolapp.State
	mounted  map[string][]*plugin
	accounts []*subscription
}

// Open starts the pool saved in the workspace, or saves the one planned
// from s on its first start, publishes it on o.Gateway and writes the
// control token. Close the server to remove the token.
func Open(ctx context.Context, s Setup, o Options) (*Server, error) {
	key := access.Key{ID: o.Key.ID, Hash: o.Key.Hash, Name: "personal"}
	w := newWorkers(s.Home, s.Plugins)
	plan, mounted, _, err := s.plan(ctx, key, w)
	if err != nil {
		return nil, err
	}
	commands := poolapp.Commands{Store: s.Store}
	if plan, err = commands.Start(ctx, key, plan); err != nil {
		return nil, err
	}
	for id, list := range mounted {
		for _, p := range list {
			w.keep(id, p)
		}
	}
	st, active, err := snapshot(s.Wire, plan.Owner, plan.Models, mounted)
	if err != nil {
		return nil, err
	}
	srv := &Server{
		gw: o.Gateway, wire: s.Wire, commands: commands, workers: w,
		readings:     &readings{store: s.Store, owner: plan.Owner},
		bootstrapKey: o.Key.ID, pollOnAdd: o.PollOnAdd,
		pool: published{state: plan, mounted: mounted, accounts: subscriptions(st, active)},
	}
	srv.gw.Apply(st)
	if err := srv.restoreReadings(ctx); err != nil {
		return nil, err
	}
	if srv.control, err = newControlToken(s.Home, o.Port); err != nil {
		return nil, err
	}
	return srv, nil
}

// Preview writes the pool that a start would serve, and which profiles
// need a login, without saving anything. keyPath is the personal key
// file, which may not exist yet.
func Preview(ctx context.Context, s Setup, keyPath string, out io.Writer) error {
	key, err := previewKey(keyPath)
	if err != nil {
		return err
	}
	plan, _, pending, err := s.plan(ctx, key, newWorkers(s.Home, s.Plugins))
	if err != nil {
		return err
	}
	return json.MarshalWrite(out, map[string]any{
		"models": plan.Models, "pools": plan.Members, "needs_login": pending, "revision": plan.Revision,
	}, json.Deterministic(true))
}

// Close removes the control token.
func (s *Server) Close() { s.control.remove() }

// Owner is the member that owns the workspace.
func (s *Server) Owner() access.Member {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pool.state.Owner
}

// Models are the aliases served, alias=provider/model.
func (s *Server) Models() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pool.state.Models
}

// Authorized reports whether r carries the control token: whether it
// comes from the local operator.
func (s *Server) Authorized(r *http.Request) bool { return s.control.authorized(r) }

// ControlKey is the control token, for the console link that the local
// operator opens.
func (s *Server) ControlKey() string { return s.control.value }

// names are the mounted accounts, provider:profile.
func (s *Server) names() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pool.names()
}

func (p *published) names() []string {
	names := make([]string, 0, len(p.accounts))
	for _, s := range p.accounts {
		names = append(names, s.report.Account)
	}
	return names
}
