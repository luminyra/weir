//go:build integration

package persistence_test

import (
	"io/fs"
	"log/slog"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/persistence/migrations"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/usage"
)

func TestUsageLedger(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	l := persistence.NewUsageLedger(st, slog.New(slog.DiscardHandler))
	id := app.DefaultID
	request := func(trace string) persistence.Usage {
		return persistence.Usage{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &id, TraceID: trace,
			Route: "m\x00", CostStatus: usage.CostPending, RoutingEvents: []usage.RoutingEvent{{Action: "skip"}}}
	}
	logged := func(trace string) []persistence.Usage {
		t.Helper()
		p, err := st.UsagePage(ctx, reports.UsageFilter{TraceID: trace}, page.Query{})
		if err != nil {
			t.Fatal(err)
		}
		return p.Items
	}
	pending := func() int64 {
		t.Helper()
		n, err := db.Get[struct {
			N int64 `db:"n"`
		}](ctx, "SELECT count(*) AS n FROM usage_pending")
		if err != nil {
			t.Fatal(err)
		}
		return n.N
	}
	expire := func() []persistence.Usage {
		t.Helper()
		if _, err := db.Exec(ctx, "UPDATE usage_pending SET expires_at = now() - interval '1 second'"); err != nil {
			t.Fatal(err)
		}
		left, err := st.ExpireUsage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return left
	}

	// A request under way is not logged; closing it logs it once, also when
	// it closes twice since the first answer was lost.
	u := request("a")
	if err := l.Open(ctx, u); err != nil || pending() != 1 || len(logged("a")) != 0 {
		t.Fatalf("open %v, %d pending", err, pending())
	}
	if left, err := st.ExpireUsage(ctx); err != nil || len(left) != 0 {
		t.Errorf("expired early %v %v", left, err)
	}
	u.Cost, u.CostStatus, u.Status = 7, usage.CostExact, 200
	for range 2 {
		if err := l.Close(ctx, u); err != nil || pending() != 0 {
			t.Fatalf("close %v, %d pending", err, pending())
		}
		if got := logged("a"); len(got) != 1 || got[0].Cost != 7 || got[0].CostStatus != usage.CostExact {
			t.Fatalf("closed %+v", got)
		}
	}

	// One left behind is logged with an unknown cost, until its instance
	// closes it after all.
	u = request("b")
	if err := l.Open(ctx, u); err != nil {
		t.Fatal(err)
	}
	if left := expire(); len(left) != 1 || left[0].ID != u.ID || pending() != 0 {
		t.Fatalf("left %+v", left)
	}
	if got := logged("b"); len(got) != 1 || got[0].CostStatus != usage.CostUnknown || got[0].ErrorKind != "interrupted" || got[0].Route != "m" || len(got[0].RoutingEvents) != 1 {
		t.Fatalf("interrupted %+v", got)
	}
	u.Cost, u.CostStatus = 9, usage.CostEstimated
	if err := l.Close(ctx, u); err != nil {
		t.Fatal(err)
	}
	if got := logged("b"); len(got) != 1 || got[0].Cost != 9 || got[0].CostStatus != usage.CostEstimated {
		t.Fatalf("closed late %+v", got)
	}

	// What the writer logged while the ledger could not stays.
	u = request("c")
	if err := l.Open(ctx, u); err != nil {
		t.Fatal(err)
	}
	u.Cost, u.CostStatus = 3, usage.CostExact
	if err := st.InsertUsage(ctx, []persistence.Usage{u}); err != nil {
		t.Fatal(err)
	}
	if left := expire(); len(left) != 0 || pending() != 0 {
		t.Errorf("left %+v", left)
	}
	if got := logged("c"); len(got) != 1 || got[0].Cost != 3 {
		t.Errorf("logged %+v", got)
	}
}

// A database of the last release upgrades with its data, and the requests
// logged before say how sure their cost is.
func TestUpgradeCostStatus(t *testing.T) {
	ctx := t.Context()
	db, err := cask.Open("pgx", cask.PoolConfig{URL: dbtest.URL(t), MaxOpenConns: 2}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	first, err := fs.ReadFile(migrations.FS, "0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, fstest.MapFS{"0001_init.sql": {Data: first}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO usage_logs (id, created_at, trace_id, status, attempts, error_kind, cost, unpriced) VALUES
		(gen_random_uuid(), now(), 'answered', 200, 1, '', 5, FALSE),
		(gen_random_uuid(), now(), 'refused', 403, 0, '', 0, FALSE),
		(gen_random_uuid(), now(), 'left before', 499, 0, 'canceled', 0, FALSE),
		(gen_random_uuid(), now(), 'left', 499, 1, 'canceled', 0, FALSE),
		(gen_random_uuid(), now(), 'broke', 200, 1, 'stream', 3, FALSE),
		(gen_random_uuid(), now(), 'no price', 200, 1, '', 0, TRUE),
		(gen_random_uuid(), now(), 'fallback', 200, 1, '', 4, TRUE)`); err != nil {
		t.Fatal(err)
	}
	st := persistence.New(db, dbtest.Keyring(t))
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p, err := st.UsagePage(ctx, reports.UsageFilter{}, page.Query{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]usage.CostStatus{"answered": usage.CostExact, "refused": usage.CostExact, "left before": usage.CostExact,
		"left": usage.CostUnknown, "broke": usage.CostEstimated, "no price": usage.CostUnknown, "fallback": usage.CostEstimated}
	for _, u := range p.Items {
		if u.CostStatus != want[u.TraceID] {
			t.Errorf("%s: %s, want %s", u.TraceID, u.CostStatus, want[u.TraceID])
		}
	}
	if a, err := st.Application(ctx, "default"); err != nil || a.DurableUsage || len(p.Items) != len(want) {
		t.Errorf("application %+v %v, %d records", a, err, len(p.Items))
	}
}
