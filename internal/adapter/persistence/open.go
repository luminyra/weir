package persistence

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
	"github.com/luminyra/cask"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/adapter/alerts"
)

// Open opens the database and its store. keys may be nil for commands
// that read no provider credential.
func Open(cfg cask.PoolConfig, keys *safe.Keyring, hook cask.Hook) (*cask.DB, *Store, error) {
	db, err := cask.Open("pgx", cfg, cask.Config{Dialect: cask.Postgres, Hook: hook})
	if err != nil {
		return nil, nil, fmt.Errorf("database: %w", err)
	}
	return db, New(db, keys), nil
}

// MigrateAll applies weir's schema and those of the budget tracker and the
// alert queue, which share the database.
func MigrateAll(ctx context.Context, db *cask.DB, st *Store) error {
	if err := st.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	bs, err := budget.NewPostgresStore(db.Pool())
	if err != nil {
		return err
	}
	if err := bs.CreateTables(ctx); err != nil {
		return fmt.Errorf("migrate budgets: %w", err)
	}
	if err := alerts.Migrate(ctx, db.Pool()); err != nil {
		return fmt.Errorf("migrate alerts: %w", err)
	}
	return nil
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
