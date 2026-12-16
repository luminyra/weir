//go:build integration

package persistence_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestQuotas(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	conn, err := pgx.Connect(ctx, dbtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "LISTEN "+persistence.QuotaChannel); err != nil {
		t.Fatal(err)
	}
	p := upstream.Provider{Name: "ds", Preset: "deepseek", Credentials: []upstream.Credential{{Label: "a", Secret: "sk-a"}},
		Quota: &upstream.QuotaSource{Kind: upstream.QuotaJSON, URL: "https://x/usage", Balance: "b", LowBalance: 3}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	got, err := st.Provider(ctx, p.ID)
	if err != nil || got.Quota == nil || got.Quota.Balance != "b" || got.Quota.LowBalance != 3 {
		t.Fatalf("provider quota %+v %v", got.Quota, err)
	}
	got.Quota = nil
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.Provider(ctx, p.ID); got.Quota != nil {
		t.Error("quota not cleared")
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	reset := now.Add(time.Hour)
	bal := 12.5
	q := upstream.Quota{ProviderID: p.ID, CredentialID: p.Credentials[0].ID, Provider: "ds", Credential: "a", Balance: &bal, Currency: "CNY",
		Windows: []upstream.QuotaWindow{{Name: "5h", Used: 1, Limit: 10, ResetsAt: &reset, Span: 18000}}, ReadAt: &now}
	if err := st.SaveQuota(ctx, q); err != nil {
		t.Fatal(err)
	}
	n, err := conn.WaitForNotification(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if parsed, err := persistence.ParseQuota(n.Payload); err != nil || parsed.Credential != "a" || *parsed.Balance != 12.5 {
		t.Errorf("notified %+v %v", parsed, err)
	}
	q.Error, q.ErrorAt = "timeout", &now
	if err := st.SaveQuota(ctx, q); err != nil {
		t.Fatal(err)
	}
	list, err := st.Quotas(ctx)
	if err != nil || len(list) != 1 || list[0].Error != "timeout" || !list[0].ReadAt.Equal(now) || len(list[0].Windows) != 1 ||
		!list[0].Windows[0].ResetsAt.Equal(reset) || *list[0].Balance != 12.5 {
		t.Fatalf("quotas %+v %v", list, err)
	}
	// A provider without credentials keeps its quota under its own ID;
	// a deleted credential's goes.
	if err := st.SaveQuota(ctx, upstream.Quota{ProviderID: p.ID, CredentialID: p.ID}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteCredential(ctx, p.Credentials[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.SweepQuotas(ctx); err != nil || n != 1 {
		t.Errorf("swept %d %v", n, err)
	}
	if err := st.DeleteProvider(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.Quotas(ctx); len(list) != 0 {
		t.Errorf("left %+v", list)
	}
	// A quota of a provider deleted meanwhile is dropped.
	if err := st.SaveQuota(ctx, upstream.Quota{ProviderID: p.ID, CredentialID: p.ID}); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.Quotas(ctx); len(list) != 0 {
		t.Errorf("saved for a deleted provider %+v", list)
	}
	if _, err := persistence.ParseQuota("{"); err == nil {
		t.Error("bad payload parsed")
	}
}
