package presets

import (
	"strings"
	"testing"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/domain/routing"
)

func TestBuiltIn(t *testing.T) {
	models, err := Load(0)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := Parse(data)
	if f.Checked == "" || len(f.Providers) < 15 {
		t.Fatalf("checked %q, %d providers", f.Checked, len(f.Providers))
	}
	routesOf := map[string]map[string]bool{}
	priced := 0
	for _, m := range models {
		if _, ok := provider.LookupPreset(m.Preset); !ok {
			t.Errorf("%s/%s: no such provider preset", m.Preset, m.Model)
		}
		if m.Source == "" || m.Checked != f.Checked || m.Route == "" || m.Info.Context == 0 && m.Kind != "image" && m.Kind != "transcription" {
			t.Errorf("%s/%s: incomplete %+v", m.Preset, m.Model, m)
		}
		if routesOf[m.Preset] == nil {
			routesOf[m.Preset] = map[string]bool{}
		}
		if routesOf[m.Preset][m.Route] {
			t.Errorf("%s: route %s twice", m.Preset, m.Route)
		}
		routesOf[m.Preset][m.Route] = true
		rt := routing.Route{Name: m.Route, Kind: m.Kind, Targets: []routing.Target{{Provider: "p", Model: m.Model}}}
		if err := rt.Validate(); err != nil {
			t.Errorf("%s/%s: %v", m.Preset, m.Model, err)
		}
		if m.Price != nil {
			priced++
		}
		if (m.Currency == CNY) != (m.Listed != nil) && m.Price != nil {
			t.Errorf("%s/%s: listed price %v in %s", m.Preset, m.Model, m.Listed, m.Currency)
		}
	}
	if priced < len(models)-2 {
		t.Errorf("%d of %d models priced", priced, len(models))
	}
	if _, err := toll.NewCatalog(Entries(models)); err != nil {
		t.Error(err)
	}
}

// OpenAI charges cache writes kept for 12 hours twice what 30-minute ones cost.
func TestLongCacheWrites(t *testing.T) {
	models, err := Load(0)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, m := range models {
		if !strings.Contains(m.Model, "gpt-6") {
			continue
		}
		levels := []map[toll.Meter]toll.Rate{m.Price.Rates}
		for _, tier := range m.Price.Tiers {
			levels = append(levels, tier.Rates)
		}
		for _, st := range m.Price.ServiceTiers {
			levels = append(levels, st.Rates)
		}
		for _, rates := range levels {
			seen++
			if short := rates[toll.CacheWrite5mTokens]; short == 0 || rates[toll.CacheWrite1hTokens] != 2*short {
				t.Errorf("%s/%s: rates %v", m.Preset, m.Model, rates)
			}
		}
	}
	if seen == 0 {
		t.Error("no model with cache writes")
	}
}

func TestConvert(t *testing.T) {
	f := File{Checked: "2026-12-16", Providers: []Provider{
		{Preset: "moonshot", Currency: CNY, Source: "https://example.cn", Models: []Model{{ID: "kimi", Context: 10, Price: &toll.Price{
			Rates:        map[toll.Meter]toll.Rate{toll.InputTokens: 13 * toll.DollarPerMillion, toll.OutputTokens: 65 * toll.DollarPerMillion},
			Tiers:        []toll.Tier{{Above: 100, Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 26 * toll.DollarPerMillion}}},
			ServiceTiers: map[string]toll.ServiceTier{"batch": {Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 6500000}, Factor: toll.One}},
		}}}},
		{Preset: "zhipu", Currency: CNY, Models: []Model{{ID: "kimi", Route: "k"}}},
		{Preset: "openai", Currency: USD, Models: []Model{{ID: "org/gpt", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 2}}}}},
	}}
	models, err := f.Models(6.5)
	if err != nil {
		t.Fatal(err)
	}
	kimi := models[0]
	if kimi.Price.Rates[toll.InputTokens] != 2*toll.DollarPerMillion || kimi.Price.Rates[toll.OutputTokens] != 10*toll.DollarPerMillion ||
		kimi.Price.Tiers[0].Rates[toll.InputTokens] != 4*toll.DollarPerMillion ||
		kimi.Price.ServiceTiers["batch"].Rates[toll.InputTokens] != toll.DollarPerMillion || kimi.Price.ServiceTiers["batch"].Factor != toll.One {
		t.Errorf("converted %+v", kimi.Price)
	}
	if kimi.Listed.Rates[toll.InputTokens] != 13*toll.DollarPerMillion || kimi.Route != "kimi" {
		t.Errorf("listed %+v route %s", kimi.Listed, kimi.Route)
	}
	if models[1].Price != nil || models[1].Route != "k" || models[2].Route != "gpt" || models[2].Listed != nil {
		t.Errorf("%+v %+v", models[1], models[2])
	}
	if def, _ := f.Models(0); def[0].Price.Rates[toll.InputTokens] != 1946108 {
		t.Errorf("default rate %v", def[0].Price.Rates)
	}

	entries := Entries(models)
	if len(entries) != 2 || entries[0].Model != "moonshot/kimi" || entries[0].Aliases[0] != "kimi" || entries[1].Aliases[0] != "org/gpt" {
		t.Errorf("entries %+v", entries)
	}
	info := Info(models)
	if info["kimi"].Context != 10 || info["zhipu/kimi"].Providers[0] != "zhipu" {
		t.Errorf("info %+v", info)
	}

	for _, bad := range []File{
		{Providers: []Provider{{Preset: "x", Currency: "EUR", Models: []Model{{ID: "m", Price: &toll.Price{}}}}}},
		{Providers: []Provider{{Preset: "x", Currency: USD, Models: []Model{{ID: "m", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: -1}}}}}}},
	} {
		if _, err := bad.Models(7); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := Parse([]byte("{")); err == nil {
		t.Error("bad JSON accepted")
	}
}
