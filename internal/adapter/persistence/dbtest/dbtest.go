// Package dbtest gives each integration test its own migrated PostgreSQL
// schema in the database named by WEIR_TEST_DATABASE_URL.
package dbtest

import (
	"os"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/adapter/alerts"
	"github.com/luminyra/weir/internal/adapter/persistence"
)

const env = "WEIR_TEST_DATABASE_URL"

// URL returns the URL of an empty schema that is dropped when the test ends.
// It skips the test when the environment names no database.
func URL(t testing.TB) string {
	t.Helper()
	if os.Getenv(env) == "" {
		t.Skip("set " + env + " or run make integration")
	}
	return casktest.URL(t, env)
}

// Keyring returns a keyring with one fixed test key.
func Keyring(t testing.TB) *safe.Keyring {
	t.Helper()
	k, err := safe.NewKeyring(safe.Key{ID: "1", Secret: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	return k.WithScheme("wenc1")
}

// Store returns a store on a fresh schema with weir's and the budget
// tables.
func Store(t testing.TB) (*cask.DB, *persistence.Store) {
	t.Helper()
	db, err := cask.Open("pgx", cask.PoolConfig{URL: URL(t), MaxOpenConns: 10, MaxIdleConns: 10}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal("cannot open the integration schema")
	}
	t.Cleanup(func() { _ = db.Close() })
	st := persistence.New(db, Keyring(t))
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatalf("cannot migrate: %v", err)
	}
	bs, err := budget.NewPostgresStore(db.Pool())
	if err != nil {
		t.Fatal(err)
	}
	if err := bs.CreateTables(t.Context()); err != nil {
		t.Fatalf("cannot migrate budgets: %v", err)
	}
	if err := alerts.Migrate(t.Context(), db.Pool()); err != nil {
		t.Fatalf("cannot migrate alerts: %v", err)
	}
	return db, st
}
