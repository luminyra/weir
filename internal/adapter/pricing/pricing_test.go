package pricing

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"

	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/adapter/translate"
)

func rates(in, out toll.Rate) toll.Price {
	return toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: in, toll.OutputTokens: out}}
}

func TestLookupOrder(t *testing.T) {
	p := New()
	now := time.Now()
	if _, ok := p.Lookup("m", "", now); ok {
		t.Error("found a price with no source")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "litellm.json")
	_ = os.WriteFile(file, []byte(`{
		"sample_spec": {"input_cost_per_token": 0},
		"lite-only": {"input_cost_per_token": 0.000001, "output_cost_per_token": 0.000002, "litellm_provider": "openai", "mode": "chat"},
		"deepseek/ds-chat": {"input_cost_per_token": 0.0000005, "output_cost_per_token": 0.000001, "litellm_provider": "deepseek", "mode": "chat"},
		"shared": {"input_cost_per_token": 0.000009, "output_cost_per_token": 0.000009, "litellm_provider": "openai", "mode": "chat"}
	}`), 0o600)
	n, err := p.LoadLiteLLM(file)
	if err != nil || n < 3 {
		t.Fatalf("litellm %d %v", n, err)
	}
	if err := p.SetCatalog([]toll.Entry{{Model: "shared", Price: rates(2*toll.DollarPerMillion, 2*toll.DollarPerMillion)}}); err != nil {
		t.Fatal(err)
	}
	p.SetModels([]routing.Model{{Name: "Override", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 7 * toll.DollarPerMillion}}}, {Name: "unpriced"}})

	for model, want := range map[string]toll.Rate{
		"override":  7 * toll.DollarPerMillion,
		"shared":    2 * toll.DollarPerMillion, // the catalog beats LiteLLM
		"lite-only": toll.DollarPerMillion,
	} {
		price, ok := p.Lookup(model, "", now)
		if !ok || price.Rates[toll.InputTokens] != want {
			t.Errorf("%s: %v %v", model, price.Rates, ok)
		}
	}
	if price, ok := p.Lookup("ds-chat", "deepseek", now); !ok || price.Rates[toll.InputTokens] != toll.DollarPerMillion/2 {
		t.Errorf("preset prefix: %v %v", price, ok)
	}
	if _, ok := p.Lookup("unpriced", "", now); ok {
		t.Error("a model without a price was priced")
	}
	if n, err := p.LoadLiteLLM(""); n != 0 || err != nil {
		t.Error(err)
	}
	if _, ok := p.Lookup("lite-only", "", now); ok {
		t.Error("removed list still prices")
	}
	if _, err := p.LoadLiteLLM(filepath.Join(dir, "none.json")); err == nil {
		t.Error("missing file accepted")
	}
	_ = os.WriteFile(file, []byte(`[1]`), 0o600)
	if _, err := p.LoadLiteLLM(file); err == nil {
		t.Error("bad file accepted")
	}
	if err := p.SetCatalog([]toll.Entry{{Model: "", Price: toll.Price{}}}); err == nil {
		t.Error("bad catalog accepted")
	}

	// The synced list comes after the configured catalog, before the file.
	if err := p.SetSynced([]toll.Entry{{Model: "synced", Price: rates(4*toll.DollarPerMillion, 4*toll.DollarPerMillion)},
		{Model: "shared", Price: rates(5*toll.DollarPerMillion, 5*toll.DollarPerMillion)}}); err != nil {
		t.Fatal(err)
	}
	if price, ok := p.Lookup("synced", "", now); !ok || price.Rates[toll.InputTokens] != 4*toll.DollarPerMillion {
		t.Errorf("synced %v %v", price, ok)
	}
	if price, _ := p.Lookup("shared", "", now); price.Rates[toll.InputTokens] != 2*toll.DollarPerMillion {
		t.Errorf("synced beat the catalog: %v", price)
	}
	if err := p.SetSynced([]toll.Entry{{Model: ""}}); err == nil {
		t.Error("bad synced list accepted")
	}
	_ = p.SetSynced(nil)
	if _, ok := p.Lookup("synced", "", now); ok {
		t.Error("removed synced list still prices")
	}
}

func TestCostAndEstimate(t *testing.T) {
	price := rates(3*toll.DollarPerMillion, 15*toll.DollarPerMillion)
	u := translate.Usage{Input: 1000, Output: 100, Reasoning: 50}
	cost, unpriced := Cost(price, true, u)
	if cost != 4_500_000 || unpriced {
		t.Errorf("cost %v %v", cost, unpriced)
	}
	cost, unpriced = Cost(price, true, translate.Usage{Input: 1, CacheRead: 10})
	if !unpriced {
		t.Errorf("cache reads without a rate: %v %v", cost, unpriced)
	}
	if cost, unpriced := Cost(toll.Price{}, false, u); cost != 0 || !unpriced {
		t.Errorf("no price: %v %v", cost, unpriced)
	}
	if cost, unpriced := Cost(toll.Price{}, false, translate.Usage{}); cost != 0 || unpriced {
		t.Errorf("no usage: %v %v", cost, unpriced)
	}
	if got := Estimate(price, true, 1000, 100); got != 4_500_000 {
		t.Errorf("estimate %v", got)
	}
	if got := Estimate(price, false, 1000, 100); got != 0 {
		t.Errorf("estimate without price %v", got)
	}
	m := Meter(u)
	if m[toll.Requests] != 1 || m[toll.ReasoningTokens] != 50 {
		t.Errorf("meter %v", m)
	}
}
