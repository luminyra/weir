package pricing

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/routing"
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

func TestPresets(t *testing.T) {
	p := New()
	now := time.Now()
	usd := func(r toll.Rate) *toll.Price { pr := rates(r, r); return &pr }
	models := []routes.PresetModel{
		{Preset: "zhipu", Model: "glm-x", Price: usd(toll.DollarPerMillion)},
		{Preset: "siliconflow", Model: "glm-x", Price: usd(2 * toll.DollarPerMillion)},
		{Preset: "openai", Model: "gpt-x", Price: usd(3 * toll.DollarPerMillion)},
		{Preset: "openai", Model: "free-meta"},
	}
	if err := p.SetPresets(models); err != nil {
		t.Fatal(err)
	}
	if len(p.Models()) != 4 {
		t.Errorf("models %d", len(p.Models()))
	}
	for _, tc := range []struct {
		model, preset string
		want          toll.Rate
		source        string
	}{
		{"glm-x", "siliconflow", 2 * toll.DollarPerMillion, routes.PricePreset}, // the vendor's own price first
		{"glm-x", "zhipu", toll.DollarPerMillion, routes.PricePreset},
		{"glm-x", "", toll.DollarPerMillion, routes.PricePreset}, // the first vendor prices the bare name
		{"glm-x", "other", toll.DollarPerMillion, routes.PricePreset},
	} {
		price, src, ok := p.Find(tc.model, tc.preset, now)
		if !ok || src != tc.source || price.Rates[toll.InputTokens] != tc.want {
			t.Errorf("%s %s: %v %s %v", tc.preset, tc.model, price.Rates, src, ok)
		}
	}
	// The vendor's own preset beats the synced list, which beats the
	// presets of other vendors; the LiteLLM file comes after them.
	if err := p.SetSynced([]toll.Entry{{Model: "gpt-x", Price: rates(9*toll.DollarPerMillion, 9*toll.DollarPerMillion)}}); err != nil {
		t.Fatal(err)
	}
	if price, src, ok := p.Find("gpt-x", "openai", now); !ok || src != routes.PricePreset || price.Rates[toll.InputTokens] != 3*toll.DollarPerMillion {
		t.Errorf("preset over synced: %v %s", price.Rates, src)
	}
	for _, preset := range []string{"azure-openai", ""} {
		if price, src, ok := p.Find("gpt-x", preset, now); !ok || src != routes.PriceSynced || price.Rates[toll.InputTokens] != 9*toll.DollarPerMillion {
			t.Errorf("%q: synced over another vendor's preset: %v %s", preset, price.Rates, src)
		}
	}
	file := filepath.Join(t.TempDir(), "litellm.json")
	_ = os.WriteFile(file, []byte(`{"glm-x": {"input_cost_per_token": 0.000008, "output_cost_per_token": 0.000008, "litellm_provider": "zhipu", "mode": "chat"},
		"lite": {"input_cost_per_token": 0.000008, "output_cost_per_token": 0.000008, "litellm_provider": "x", "mode": "chat"}}`), 0o600)
	if _, err := p.LoadLiteLLM(file); err != nil {
		t.Fatal(err)
	}
	if _, src, _ := p.Find("glm-x", "zhipu", now); src != routes.PricePreset {
		t.Errorf("preset over the LiteLLM file: %s", src)
	}
	if _, src, _ := p.Find("lite", "", now); src != routes.PriceLiteLLM {
		t.Errorf("LiteLLM file: %s", src)
	}
	p.SetModels([]routing.Model{{Name: "glm-x", Price: usd(5 * toll.DollarPerMillion)}})
	if _, src, _ := p.Find("glm-x", "zhipu", now); src != routes.PriceCustom {
		t.Errorf("custom over preset: %s", src)
	}
	if err := p.SetCatalog([]toll.Entry{{Model: "gpt-x", Price: rates(1, 1)}}); err != nil {
		t.Fatal(err)
	}
	if _, src, _ := p.Find("gpt-x", "openai", now); src != routes.PriceCatalogFile {
		t.Errorf("catalog file: %s", src)
	}
	if err := p.SetPresets([]routes.PresetModel{{Preset: "a", Model: "m", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: -1}}}}); err == nil {
		t.Error("bad preset price accepted")
	}
}

// A price kept for "<preset>/<model>" is that preset's alone, and wins there
// over the one of the model.
func TestPresetOverride(t *testing.T) {
	p := New()
	now := time.Now()
	usd := func(r toll.Rate) *toll.Price { pr := rates(r, r); return &pr }
	if err := p.SetPresets([]routes.PresetModel{{Preset: "openai", Model: "gpt-x", Price: usd(toll.DollarPerMillion)}}); err != nil {
		t.Fatal(err)
	}
	own := routing.Model{Name: "OpenAI/GPT-x", Price: usd(5 * toll.DollarPerMillion)}
	for _, tc := range []struct {
		models        []routing.Model
		model, preset string
		want          toll.Rate
		source        string
	}{
		{[]routing.Model{own}, "gpt-x", "openai", 5 * toll.DollarPerMillion, routes.PriceCustom},
		{[]routing.Model{own}, "gpt-x", "azure-openai", toll.DollarPerMillion, routes.PricePreset},
		{[]routing.Model{own, {Name: "gpt-x", Price: usd(7 * toll.DollarPerMillion)}}, "gpt-x", "openai", 5 * toll.DollarPerMillion, routes.PriceCustom},
		{[]routing.Model{own, {Name: "gpt-x", Price: usd(7 * toll.DollarPerMillion)}}, "gpt-x", "relay", 7 * toll.DollarPerMillion, routes.PriceCustom},
		{[]routing.Model{{Name: "openai/gpt-x"}, {Name: "gpt-x", Price: usd(7 * toll.DollarPerMillion)}}, "gpt-x", "openai", 7 * toll.DollarPerMillion, routes.PriceCustom},
		// A relay's own model name may hold a slash.
		{[]routing.Model{own}, "openai/gpt-x", "openrouter", 5 * toll.DollarPerMillion, routes.PriceCustom},
	} {
		p.SetModels(tc.models)
		if price, src, ok := p.Find(tc.model, tc.preset, now); !ok || src != tc.source || price.Rates[toll.InputTokens] != tc.want {
			t.Errorf("%s at %s: %v %s %v", tc.model, tc.preset, price.Rates, src, ok)
		}
	}
}
