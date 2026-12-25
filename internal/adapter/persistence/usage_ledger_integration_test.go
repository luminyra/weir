//go:build integration

package persistence_test

import (
	"context"
	"io/fs"
	"log/slog"
	"slices"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/persistence/migrations"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/usage"
)

func TestUsageLedger(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	l := persistence.NewUsageLedger(st, persistence.UsageLedgerConfig{Logger: slog.New(slog.DiscardHandler)})
	id := app.DefaultID
	request := func(trace string) persistence.Usage {
		return persistence.Usage{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &id, TraceID: trace,
			Route: "m\x00", EndUser: "7f3c9e", CostStatus: usage.CostPending, RoutingEvents: []usage.RoutingEvent{{Action: "skip"}}}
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
	if got := logged("b"); len(got) != 1 || got[0].CostStatus != usage.CostUnknown || got[0].ErrorKind != "interrupted" || got[0].Route != "m" || got[0].EndUser != "7f3c9e" || len(got[0].RoutingEvents) != 1 {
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

// A round that cannot renew the requests under way must not take them for
// those of an instance that is gone.
func TestLedgerKeepsWhatItCannotRenew(t *testing.T) {
	db, st := dbtest.Store(t)
	l := persistence.NewUsageLedger(st, persistence.UsageLedgerConfig{Logger: slog.New(slog.DiscardHandler)})
	id := app.DefaultID
	if err := l.Open(t.Context(), persistence.Usage{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &id, TraceID: "a"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"UPDATE usage_pending SET expires_at = now() - interval '1 second'",
		"CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no renewal'; END $$",
		"CREATE TRIGGER refuse BEFORE UPDATE ON usage_pending FOR EACH ROW EXECUTE FUNCTION refuse()"} {
		if _, err := db.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := l.Run(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := st.UsagePage(t.Context(), reports.UsageFilter{TraceID: "a"}, page.Query{})
	if err != nil || len(p.Items) != 0 {
		t.Errorf("taken for interrupted: %+v %v", p.Items, err)
	}
}

// The totals of a trace are of all its requests, however many it lists.
func TestTraceUsage(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	l := persistence.NewUsageLedger(st, persistence.UsageLedgerConfig{Logger: slog.New(slog.DiscardHandler)})
	id, foreign, start := app.DefaultID, uuid.NewV7(), time.Now().Add(-time.Minute)
	record := func(n int, trace string, status usage.CostStatus) persistence.Usage {
		at := start.Add(time.Duration(n) * time.Millisecond)
		return persistence.Usage{ID: uuid.NewV7(), CreatedAt: at, ApplicationID: &id, TraceID: trace, Cost: 2, CostStatus: status}
	}
	var many []persistence.Usage
	for n := range 250 {
		many = append(many, record(n, "many", usage.CostExact))
	}
	low, unknown, others := record(300, "low", usage.CostEstimated), record(0, "unknown", usage.CostUnknown), record(0, "many", usage.CostUnknown)
	low.CostMayBeLow, others.ApplicationID = true, &foreign
	if err := st.InsertUsage(ctx, append(many, low, record(1, "low", usage.CostExact), unknown, others)); err != nil {
		t.Fatal(err)
	}
	check := func(trace string, count, listed int, cost int64, status usage.CostStatus, low bool) {
		t.Helper()
		u, err := st.TraceUsage(ctx, id, trace, 100)
		if err != nil || u.Requests != count || len(u.First) != listed || int64(u.Cost) != cost || u.Status != status || u.CostMayBeLow != low {
			t.Errorf("%s: %d requests, %d listed, %d %s low=%v, %v", trace, u.Requests, len(u.First), u.Cost, u.Status, u.CostMayBeLow, err)
		}
		if !slices.IsSortedFunc(u.First, func(a, b persistence.Usage) int { return a.CreatedAt.Compare(b.CreatedAt) }) {
			t.Errorf("%s: not in order", trace)
		}
	}
	check("many", 250, 100, 500, usage.CostExact, false)
	check("low", 2, 2, 4, usage.CostEstimated, true)
	check("unknown", 1, 1, 2, usage.CostUnknown, false)
	check("none", 0, 0, 0, "", false)

	// What was withheld is of all requests too, listed or not.
	var long []persistence.Usage
	for n := range 103 {
		r := record(n, "long", usage.CostExact)
		r.Cost = 1000
		if n == 50 || n > 100 {
			r.Cost, r.ErrorKind = 50_000_000, inference.Unstored
		}
		long = append(long, r)
	}
	if err := st.InsertUsage(ctx, long); err != nil {
		t.Fatal(err)
	}
	if u, err := st.TraceUsage(ctx, id, "long", 100); err != nil || u.Requests != 103 || u.Cost != 150_100_000 || u.Withheld != 150_000_000 {
		t.Errorf("%d requests, %s of %s withheld, %v", u.Requests, u.Withheld, u.Cost, err)
	}

	// A request under way counts once, also when it is logged already.
	running := record(400, "many", usage.CostPending)
	running.Cost = 0
	if err := l.Open(ctx, running); err != nil {
		t.Fatal(err)
	}
	check("many", 251, 100, 500, usage.CostPending, false)
	running.Cost, running.CostStatus = 2, usage.CostExact
	if err := st.InsertUsage(ctx, []persistence.Usage{running}); err != nil {
		t.Fatal(err)
	}
	check("many", 251, 100, 502, usage.CostExact, false)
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
