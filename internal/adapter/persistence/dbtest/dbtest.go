// Package dbtest gives each integration test its own migrated PostgreSQL
// schema in the database named by WEIR_TEST_DATABASE_URL.
package dbtest

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"uuid"

	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
	"github.com/luminyra/cask"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/adapter/alerts"
	"github.com/luminyra/weir/internal/adapter/persistence"
)

// URL creates an empty schema and returns a connection URL whose
// search_path selects it. The schema is dropped when the test ends.
func URL(t testing.TB) string {
	t.Helper()
	dsn := os.Getenv("WEIR_TEST_DATABASE_URL")
	base, err := url.Parse(dsn)
	if err != nil || dsn == "" {
		t.Skip("set WEIR_TEST_DATABASE_URL or run make integration")
	}
	root, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the integration database")
	}
	t.Cleanup(func() { _ = root.Close() })
	schema := "test_" + strings.ReplaceAll(uuid.NewV7().String(), "-", "")
	if _, err := root.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("cannot create the integration schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := root.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("cannot drop the integration schema")
		}
	})
	params := base.Query()
	params.Set("search_path", schema)
	base.RawQuery = params.Encode()
	return base.String()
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
