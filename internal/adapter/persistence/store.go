// Package persistence keeps weir's data in PostgreSQL with cask: members,
// projects, keys, providers, routes, model prices, budgets, usage logs and
// the audit log. Provider credentials are sealed before they are written.
package persistence

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/adapter/persistence/migrations"
	"github.com/luminyra/weir/internal/domain"
)

// Channel is the PostgreSQL notification channel that tells every weir
// instance to reload its configuration.
const Channel = "weir_config"

// Store reads and writes weir's tables.
type Store struct {
	db   *cask.DB
	keys *safe.Keyring
	now  func() time.Time

	members      *cask.Table[memberPO]
	projects     *cask.Table[projectPO]
	applications *cask.Table[applicationPO]
	apiKeys      *cask.Table[keyPO]
	providers    *cask.Table[providerPO]
	credentials  *cask.Table[credentialPO]
	routes       *cask.Table[routePO]
	models       *cask.Table[modelPO]
	budgets      *cask.Table[budgetPO]
	usage        *cask.Table[usagePO]
	audit        *cask.Table[auditPO]
	alerts       *cask.Table[alertEndpointPO]
	proxies      *cask.Table[proxyPO]
	safety       *cask.Table[safetyPolicyPO]
	mcpServers   *cask.Table[mcpServerPO]
	mcpCalls     *cask.Table[mcpCallPO]

	// refreshing holds a lock per OAuth credential being refreshed, so
	// that the requests of one instance wait for one refresh instead of
	// each holding a connection while it waits for the row lock.
	refreshing sync.Map // uuid.UUID → chan struct{}
}

// New returns a store on db that seals credentials with keys.
func New(db *cask.DB, keys *safe.Keyring) *Store {
	return &Store{
		db: db, keys: keys, now: time.Now,
		members:      db.Table[memberPO]("members"),
		projects:     db.Table[projectPO]("projects"),
		applications: db.Table[applicationPO]("applications"),
		apiKeys:      db.Table[keyPO]("keys"),
		providers:    db.Table[providerPO]("providers"),
		credentials:  db.Table[credentialPO]("provider_credentials"),
		routes:       db.Table[routePO]("routes"),
		models:       db.Table[modelPO]("models"),
		budgets:      db.Table[budgetPO]("budgets"),
		usage:        db.Table[usagePO]("usage_logs"),
		audit:        db.Table[auditPO]("audit_log"),
		alerts:       db.Table[alertEndpointPO]("alert_endpoints"),
		proxies:      db.Table[proxyPO]("proxies"),
		safety:       db.Table[safetyPolicyPO]("safety_policies"),
		mcpServers:   db.Table[mcpServerPO]("mcp_servers"),
		mcpCalls:     db.Table[mcpCallPO]("mcp_calls"),
	}
}

// DB returns the underlying database.
func (s *Store) DB() *cask.DB { return s.db }

// Migrate applies weir's schema.
func (s *Store) Migrate(ctx context.Context) error { return s.db.Migrate(ctx, migrations.FS) }

// Notify tells every instance listening on [Channel] to reload. Within a
// transaction it is sent when the transaction commits.
func (s *Store) Notify(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "SELECT pg_notify('"+Channel+"', '')")
	return err
}

// Tx runs fn in a transaction.
func (s *Store) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

func (s *Store) stamp() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// mapErr turns cask's errors into the domain's.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, cask.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, cask.ErrConflict):
		return domain.ErrConflict
	}
	return err
}

// mapRows converts each row to the domain with f.
func mapRows[P, D any](rows []P, f func(P) D) []D {
	out := make([]D, len(rows))
	for i, r := range rows {
		out[i] = f(r)
	}
	return out
}
