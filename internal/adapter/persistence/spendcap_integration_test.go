//go:build integration

package persistence_test

import (
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestModelsPriceRateSpendCap(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	p := upstream.Provider{Name: "p", Preset: "openai", Models: []string{"gpt-a", "gpt-b"},
		Credentials: []upstream.Credential{{Label: "a", Secret: "sk-a", PriceRate: "0.500", SpendCap: &upstream.SpendCap{Amount: "12.5", Window: "5h"}}}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	got, err := st.Provider(ctx, p.ID)
	if err != nil || !slices.Equal(got.Models, []string{"gpt-a", "gpt-b"}) {
		t.Fatalf("models %v %v", got.Models, err)
	}
	c := got.Credentials[0]
	if c.PriceRate != "0.5" || c.SpendCap == nil || *c.SpendCap != (upstream.SpendCap{Amount: "12.50", Window: "5h"}) {
		t.Fatalf("credential %+v", c)
	}
	// Clearing.
	got.Models = nil
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	c.PriceRate, c.SpendCap = "", nil
	if err := st.UpdateCredential(ctx, &c); err != nil {
		t.Fatal(err)
	}
	listed, err := st.ProvidersPage(ctx, page.Query{})
	if err != nil || len(listed.Items) != 1 || listed.Items[0].Models != nil {
		t.Fatalf("cleared models %+v %v", listed.Items, err)
	}
	if c, _ := st.Credential(ctx, c.ID); c.PriceRate != "" || c.SpendCap != nil {
		t.Errorf("cleared credential %+v", c)
	}
	c.PriceRate, c.SpendCap = "2", &upstream.SpendCap{Amount: "1", Window: "month"}
	if err := st.UpdateCredential(ctx, &c); err != nil {
		t.Fatal(err)
	}
	if c, _ := st.Credential(ctx, c.ID); c.PriceRate != "2" || c.SpendCap.Window != "month" {
		t.Errorf("set credential %+v", c)
	}
	// A rate the domain refuses is refused by the table too.
	if _, err := st.DB().Exec(ctx, "UPDATE provider_credentials SET price_rate = '0.0005' WHERE id = @id", cask.Args{"id": c.ID}); err == nil {
		t.Error("bad price_rate stored")
	}
}

func TestCredentialSpend(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	from := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	at := func(d time.Duration) time.Time { return from.Add(d) }
	rows := []persistence.Usage{
		{ID: uuid.NewV7(), CreatedAt: at(10 * time.Minute), Provider: "p", Credential: "a", Cost: 100},
		{ID: uuid.NewV7(), CreatedAt: at(50 * time.Minute), Provider: "p", Credential: "a", Cost: 50},
		{ID: uuid.NewV7(), CreatedAt: at(2*time.Hour + time.Minute), Provider: "p", Credential: "a", Cost: 7},
		{ID: uuid.NewV7(), CreatedAt: at(-time.Minute), Provider: "p", Credential: "a", Cost: 1000},     // before
		{ID: uuid.NewV7(), CreatedAt: at(3 * time.Hour), Provider: "p", Credential: "a", Cost: 1000},    // after
		{ID: uuid.NewV7(), CreatedAt: at(time.Minute), Provider: "p", Credential: "b", Cost: 1000},      // another credential
		{ID: uuid.NewV7(), CreatedAt: at(time.Minute), Provider: "q", Credential: "a", Cost: 1000},      // another provider
		{ID: uuid.NewV7(), CreatedAt: at(time.Minute), Provider: "P", Credential: "a", Cost: toll.Cent}, // names are exact
	}
	if err := st.InsertUsage(ctx, rows); err != nil {
		t.Fatal(err)
	}
	got, err := st.CredentialSpend(ctx, "p", "a", from, time.Hour, 3)
	if err != nil || !slices.Equal(got, []toll.Amount{150, 0, 7}) {
		t.Errorf("buckets %v %v", got, err)
	}
	got, err = st.CredentialSpend(ctx, "p", "a", from, 3*time.Hour, 1)
	if err != nil || !slices.Equal(got, []toll.Amount{157}) {
		t.Errorf("one bucket %v %v", got, err)
	}
	if got, err := st.CredentialSpend(ctx, "p", "none", from, time.Hour, 2); err != nil || !slices.Equal(got, []toll.Amount{0, 0}) {
		t.Errorf("none %v %v", got, err)
	}
}
