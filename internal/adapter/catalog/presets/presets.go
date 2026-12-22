// Package presets holds the models weir knows without syncing a catalog:
// for each provider preset its common models, their metadata, the route a
// preset creates for each, and their prices, checked against the vendors'
// pricing pages on the day the file records. scripts/catalog.go writes
// models.json from LiteLLM's price list and models.dev; make catalog runs
// it.
//
// Vendors that bill in yuan keep yuan prices in the file. Load converts
// them to US dollars at the rate it is given, the configuration's
// pricing.cny_per_usd.
package presets

import (
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"math"
	"strings"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/routes"
)

//go:embed models.json
var data []byte

// The currencies of the file.
const (
	USD = "USD"
	CNY = "CNY"
)

// DefaultCNYPerUSD is the yuan per US dollar Load uses when given none,
// near the mid-December 2026 rate. Set pricing.cny_per_usd to the rate
// your books use.
const DefaultCNYPerUSD = 6.68

// File is models.json.
type File struct {
	// Checked is the day the prices were checked, YYYY-MM-DD.
	Checked   string     `json:"checked"`
	Providers []Provider `json:"providers"`
}

// Provider is the models of one provider preset.
type Provider struct {
	Preset string `json:"preset"`
	// Currency is the currency of the prices: USD or CNY.
	Currency string `json:"currency"`
	// Source is the vendor's pricing page.
	Source string  `json:"source"`
	Models []Model `json:"models"`
}

// Model is one model of a provider preset.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Route names the route a preset creates; empty is the model ID.
	Route string `json:"route,omitempty"`
	// Kind is the route kind: chat, the default, embedding, rerank or
	// image.
	Kind      string      `json:"kind,omitempty"`
	Context   int         `json:"context,omitzero"`
	Output    int         `json:"output,omitzero"`
	Input     []string    `json:"input_modalities,omitempty"`
	Outputs   []string    `json:"output_modalities,omitempty"`
	Reasoning bool        `json:"reasoning,omitzero"`
	ToolCall  bool        `json:"tool_call,omitzero"`
	Price     *toll.Price `json:"price,omitempty"`
}

// Parse reads a models.json.
func Parse(b []byte) (File, error) {
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("model presets: %w", err)
	}
	return f, nil
}

// Load returns the built-in models with their prices in US dollars,
// converting yuan at cnyPerUSD yuan to the dollar; zero or less uses
// DefaultCNYPerUSD.
func Load(cnyPerUSD float64) ([]routes.PresetModel, error) {
	f, err := Parse(data)
	if err != nil {
		return nil, err
	}
	return f.Models(cnyPerUSD)
}

// Models returns the file's models with their prices in US dollars.
func (f File) Models(cnyPerUSD float64) ([]routes.PresetModel, error) {
	if cnyPerUSD <= 0 {
		cnyPerUSD = DefaultCNYPerUSD
	}
	var out []routes.PresetModel
	for _, p := range f.Providers {
		for _, m := range p.Models {
			pm := routes.PresetModel{
				Preset: p.Preset, Model: m.ID, Route: m.Route, Kind: m.Kind,
				Info: routes.ModelInfo{
					Name: m.Name, Context: m.Context, Output: m.Output,
					Input: m.Input, Outputs: m.Outputs, Reasoning: m.Reasoning, ToolCall: m.ToolCall,
					Providers: []string{p.Preset},
				},
				Currency: p.Currency, Source: p.Source, Checked: f.Checked,
			}
			if pm.Route == "" {
				pm.Route = m.ID[strings.LastIndex(m.ID, "/")+1:]
			}
			if m.Price != nil {
				if err := m.Price.Validate(); err != nil {
					return nil, fmt.Errorf("model presets: %s/%s: %w", p.Preset, m.ID, err)
				}
				switch p.Currency {
				case USD:
					pm.Price = m.Price
				case CNY:
					listed := *m.Price
					pm.Listed = &listed
					usd := convert(*m.Price, cnyPerUSD)
					pm.Price = &usd
				default:
					return nil, fmt.Errorf("model presets: %s: unknown currency %q", p.Preset, p.Currency)
				}
			}
			out = append(out, pm)
		}
	}
	return out, nil
}

// Entries returns the toll entries of the priced models, each named
// "<preset>/<model>"; the first preset to list a model also prices its
// bare name.
func Entries(models []routes.PresetModel) []toll.Entry {
	seen := map[string]bool{}
	var out []toll.Entry
	for _, m := range models {
		if m.Price == nil {
			continue
		}
		name := strings.ToLower(m.Preset + "/" + m.Model)
		if seen[name] {
			continue
		}
		seen[name] = true
		e := toll.Entry{Model: name, Price: *m.Price}
		if bare := strings.ToLower(m.Model); !seen[bare] {
			seen[bare] = true
			e.Aliases = []string{bare}
		}
		out = append(out, e)
	}
	return out
}

// Info returns the models' metadata by "<preset>/<model>" and, for the
// first preset to list a model, by its bare name.
func Info(models []routes.PresetModel) map[string]routes.ModelInfo {
	out := map[string]routes.ModelInfo{}
	for _, m := range models {
		out[strings.ToLower(m.Preset+"/"+m.Model)] = m.Info
		if bare := strings.ToLower(m.Model); out[bare].Name == "" && out[bare].Context == 0 {
			out[bare] = m.Info
		}
	}
	return out
}

// convert turns a yuan price into dollars.
func convert(p toll.Price, cnyPerUSD float64) toll.Price {
	rates := func(in map[toll.Meter]toll.Rate) map[toll.Meter]toll.Rate {
		if in == nil {
			return nil
		}
		out := make(map[toll.Meter]toll.Rate, len(in))
		for m, r := range in {
			out[m] = toll.Rate(math.Round(float64(r) / cnyPerUSD))
		}
		return out
	}
	tiers := func(in []toll.Tier) []toll.Tier {
		var out []toll.Tier
		for _, t := range in {
			out = append(out, toll.Tier{On: t.On, Above: t.Above, Rates: rates(t.Rates)})
		}
		return out
	}
	out := toll.Price{Rates: rates(p.Rates), Tiers: tiers(p.Tiers)}
	if p.ServiceTiers != nil {
		out.ServiceTiers = make(map[string]toll.ServiceTier, len(p.ServiceTiers))
		for name, st := range p.ServiceTiers {
			out.ServiceTiers[name] = toll.ServiceTier{Rates: rates(st.Rates), Tiers: tiers(st.Tiers), Factor: st.Factor}
		}
	}
	return out
}
