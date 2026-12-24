//go:build integration

package persistence_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luminyra/cask"
	"github.com/luminyra/resil"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestCooldowns(t *testing.T) {
	ctx := context.Background()
	db, st := dbtest.Store(t)
	conn, err := pgx.Connect(ctx, dbtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "LISTEN "+persistence.HealthChannel); err != nil {
		t.Fatal(err)
	}

	until := time.Now().Add(time.Minute).UTC().Truncate(time.Microsecond)
	c := upstream.Cooldown{Target: "a|m", Until: until, RateLimit: true}
	if err := st.SetCooldown(ctx, c); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	n, err := conn.WaitForNotification(wait)
	if err != nil {
		t.Fatal(err)
	}
	got, err := persistence.ParseCooldown(n.Payload)
	if err != nil || got.Target != c.Target || !got.Until.Equal(until) || !got.RateLimit {
		t.Errorf("notified %+v, %v", got, err)
	}
	// A shorter cooldown neither replaces it nor notifies.
	if err := st.SetCooldown(ctx, upstream.Cooldown{Target: "a|m", Until: until.Add(-30 * time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCooldown(ctx, upstream.Cooldown{Target: "b|m", Until: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	list, err := st.Cooldowns(ctx)
	if err != nil || len(list) != 1 || !list[0].Until.Equal(until) || !list[0].RateLimit {
		t.Errorf("cooldowns %+v, %v", list, err)
	}
	quick, cancel2 := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel2()
	if n, err := conn.WaitForNotification(quick); err == nil && n.Payload != "" {
		if c, _ := persistence.ParseCooldown(n.Payload); c.Target == "a|m" {
			t.Errorf("shorter cooldown notified: %s", n.Payload)
		}
	}
	if n, err := st.SweepCooldowns(ctx); err != nil || n != 1 {
		t.Errorf("swept %d, %v", n, err)
	}
	// A probe ends a cooldown early, for every instance.
	if err := st.ClearCooldown(ctx, "a|m"); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := conn.WaitForNotification(wait)
		if err != nil {
			t.Fatal(err)
		}
		if c, _ := persistence.ParseCooldown(n.Payload); c.Clear {
			if c.Target != "a|m" {
				t.Errorf("cleared %+v", c)
			}
			break
		}
	}
	if list, _ := st.Cooldowns(ctx); len(list) != 0 {
		t.Errorf("cooldowns after the clear %+v", list)
	}

	// Keys expiring within a week, not revoked.
	m := access.Member{Name: "m", Role: access.RoleMember}
	if err := st.CreateMember(ctx, &m); err != nil {
		t.Fatal(err)
	}
	soon, later := time.Now().Add(24*time.Hour), time.Now().Add(30*24*time.Hour)
	for i, exp := range []*time.Time{&soon, &later, nil} {
		k := access.Key{ID: fmt.Sprintf("k%d", i), MemberID: m.ID, ExpiresAt: exp}
		if err := st.CreateKey(ctx, &k); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := st.KeysExpiring(ctx, time.Now(), time.Now().Add(7*24*time.Hour))
	if err != nil || len(keys) != 1 || keys[0].ID != "k0" {
		t.Errorf("expiring %+v %v", keys, err)
	}

	// The keys' rate counters live in the migrated table.
	counters, err := resil.NewSQLCounterStore(db.Pool(), persistence.CounterTable)
	if err != nil {
		t.Fatal(err)
	}
	l, err := resil.NewSharedLimiter(counters, "weir_rpm_2", resil.SharedLimiterConfig{Limit: 2, Window: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !l.Allow(ctx, "k") || !l.Allow(ctx, "k") || l.Allow(ctx, "k") {
		t.Error("limit of 2 not held")
	}
	if _, err := counters.DeleteExpired(ctx); err != nil {
		t.Error(err)
	}
}

func TestCatalogSources(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	if v, err := st.CatalogVersion(ctx); err != nil || !v.IsZero() {
		t.Errorf("empty version %v %v", v, err)
	}
	if src, err := st.CatalogSource(ctx, catalog.LiteLLM); err != nil || src.Data != nil || src.Name != catalog.LiteLLM {
		t.Errorf("missing source %+v %v", src, err)
	}
	if ok, err := st.ClaimCatalogSync(ctx, catalog.LiteLLM, time.Hour, false); err != nil || !ok {
		t.Fatalf("first claim %v %v", ok, err)
	}
	if ok, _ := st.ClaimCatalogSync(ctx, catalog.LiteLLM, time.Hour, false); ok {
		t.Error("claimed twice within the interval")
	}
	if ok, _ := st.ClaimCatalogSync(ctx, catalog.LiteLLM, time.Hour, true); !ok {
		t.Error("forced claim refused")
	}
	if ok, _ := st.ClaimCatalogSync(ctx, catalog.LiteLLM, 0, false); !ok {
		t.Error("claim after the interval refused")
	}
	if err := st.SaveCatalogSource(ctx, catalog.Source{Name: catalog.LiteLLM, URL: "https://x", Data: []byte(`[{"model":"m","price":{}}]`), Models: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.FailCatalogSync(ctx, catalog.LiteLLM, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := st.FailCatalogSync(ctx, catalog.ModelsDev, "never worked"); err != nil {
		t.Fatal(err)
	}
	src, err := st.CatalogSource(ctx, catalog.LiteLLM)
	if err != nil || src.Error != "boom" || src.Models != 1 || src.SyncedAt.IsZero() || !strings.Contains(string(src.Data), `"model"`) {
		t.Errorf("source %+v %v", src, err)
	}
	if v, _ := st.CatalogVersion(ctx); !v.Equal(src.SyncedAt) {
		t.Errorf("version %v, synced %v", v, src.SyncedAt)
	}
	list, err := st.CatalogSources(ctx)
	if err != nil || len(list) != 2 || list[0].Data != nil || list[1].Error != "never worked" {
		t.Errorf("sources %+v %v", list, err)
	}
}

func TestLeases(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	if ok, err := st.ClaimLease(ctx, "probe", "a", time.Hour); err != nil || !ok {
		t.Fatalf("first claim %v %v", ok, err)
	}
	if ok, err := st.ClaimLease(ctx, "probe", "b", time.Hour); err != nil || ok {
		t.Errorf("taken from its holder %v %v", ok, err)
	}
	if ok, _ := st.ClaimLease(ctx, "probe", "a", time.Hour); !ok {
		t.Error("renewal refused")
	}
	if ok, _ := st.ClaimLease(ctx, "other", "b", time.Hour); !ok {
		t.Error("another lease refused")
	}
	// An expired lease goes to whoever claims it.
	if ok, _ := st.ClaimLease(ctx, "probe", "a", -time.Second); !ok {
		t.Error("renewal refused")
	}
	if ok, _ := st.ClaimLease(ctx, "probe", "b", time.Hour); !ok {
		t.Error("expired lease not taken")
	}
	// Only the holder lets it go.
	if err := st.ReleaseLease(ctx, "probe", "a"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.ClaimLease(ctx, "probe", "a", time.Hour); ok {
		t.Error("released by another")
	}
	if err := st.ReleaseLease(ctx, "probe", "b"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.ClaimLease(ctx, "probe", "a", time.Hour); !ok {
		t.Error("released lease not taken")
	}
}

func TestAffinity(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	now := time.Now()
	if _, _, ok, err := st.Affinity(ctx, "k"); err != nil || ok {
		t.Fatalf("unknown session %v %v", ok, err)
	}
	if err := st.SaveAffinity(ctx, "k", "a|m|c", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// A shorter time for the same target keeps the longer one; another
	// target takes over.
	_ = st.SaveAffinity(ctx, "k", "a|m|c", now.Add(time.Minute))
	if target, until, ok, err := st.Affinity(ctx, "k"); err != nil || !ok || target != "a|m|c" || until.Before(now.Add(59*time.Minute)) {
		t.Errorf("kept %q %v %v %v", target, until, ok, err)
	}
	_ = st.SaveAffinity(ctx, "k", "b|m|c", now.Add(time.Minute))
	if target, _, _, _ := st.Affinity(ctx, "k"); target != "b|m|c" {
		t.Errorf("moved to %q", target)
	}
	_ = st.SaveAffinity(ctx, "cold", "a|m|c", now.Add(-time.Minute))
	if _, _, ok, _ := st.Affinity(ctx, "cold"); ok {
		t.Error("a cold session was returned")
	}
	if n, err := st.SweepAffinity(ctx); err != nil || n != 1 {
		t.Errorf("swept %d, %v", n, err)
	}
}

func TestExpiredCredentialSlotIsReclaimed(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	p := upstream.Provider{Name: "pool", Preset: "openai"}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	cred := upstream.Credential{ProviderID: p.ID, Label: "default", Secret: "test", MaxConcurrency: 1}
	if err := st.CreateCredential(ctx, &cred); err != nil {
		t.Fatal(err)
	}
	_, first, err := st.HoldCredential(ctx, cred.ID, time.Time{})
	if err != nil || first == nil {
		t.Fatalf("first lease: %v", err)
	}
	defer first()
	if _, release, err := st.HoldCredential(ctx, cred.ID, time.Time{}); err != nil || release != nil {
		t.Fatalf("full credential admitted another request: %v", err)
	}
	if _, err := db.Exec(ctx, "UPDATE credential_slots SET expires_at = clock_timestamp() - interval '1 second'", cask.Args{}); err != nil {
		t.Fatal(err)
	}
	_, second, err := st.HoldCredential(ctx, cred.ID, time.Time{})
	if err != nil || second == nil {
		t.Fatalf("expired lease was not reclaimed: %v", err)
	}
	defer second()
	first()
	if err := st.SweepCredentialSlots(ctx); err != nil {
		t.Fatal(err)
	}
	if _, release, err := st.HoldCredential(ctx, cred.ID, time.Time{}); err != nil || release != nil {
		t.Fatalf("releasing the expired lease freed its replacement: %v", err)
	}
}

func TestPaceCredential(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	p := upstream.Provider{Name: "paced", Preset: "openai"}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	cred := upstream.Credential{ProviderID: p.ID, Label: "default", Secret: "test", MinIntervalMillis: 1000, SearchMinIntervalMillis: 500}
	if err := st.CreateCredential(ctx, &cred); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Credential(ctx, cred.ID); err != nil || got.MinIntervalMillis != 1000 || got.SearchMinIntervalMillis != 500 {
		t.Fatalf("stored %+v %v", got, err)
	}
	began := time.Now()
	// least is a wait of d counted from the first start, as of now: calls
	// may be slow.
	least := func(d time.Duration) time.Duration { return d - time.Since(began) }
	if wait, ok, err := st.PaceCredential(ctx, cred.ID, upstream.PaceModel, time.Second, 0); err != nil || !ok || wait != 0 {
		t.Fatalf("first %v %v %v", wait, ok, err)
	}
	// The next start is a second away: not within no wait, within two.
	if wait, ok, err := st.PaceCredential(ctx, cred.ID, upstream.PaceModel, time.Second, 0); err != nil || ok || wait < least(time.Second) {
		t.Errorf("refused %v %v %v", wait, ok, err)
	}
	if wait, ok, err := st.PaceCredential(ctx, cred.ID, upstream.PaceModel, time.Second, 2*time.Second); err != nil || !ok || wait < least(time.Second) {
		t.Errorf("reserved %v %v %v", wait, ok, err)
	}
	// The reservation moved the next start a second further.
	if wait, ok, _ := st.PaceCredential(ctx, cred.ID, upstream.PaceModel, time.Second, 0); ok || wait < least(2*time.Second) {
		t.Errorf("after a reservation %v %v", wait, ok)
	}
	// Search calls are paced apart from model calls.
	if _, ok, err := st.PaceCredential(ctx, cred.ID, upstream.PaceSearch, 500*time.Millisecond, 0); err != nil || !ok {
		t.Errorf("search %v %v", ok, err)
	}
	// A route may queue long enough for a paced credential.
	rt := routing.Route{Name: "slow", Strategy: routing.StrategyPriority, QueueLimit: 8, QueueWaitMillis: routing.MaxQueueWaitMillis,
		Targets: []routing.Target{{Provider: "paced", Model: "m"}}}
	if err := st.CreateRoute(ctx, &rt); err != nil {
		t.Errorf("route with a long queue: %v", err)
	}
}
