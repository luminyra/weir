// Package pricing prices requests with toll: from the model prices kept in
// the database, then the configured catalog, then the built-in model
// presets of the provider's own preset, then the synced LiteLLM price list,
// then the other built-in presets, then an imported LiteLLM price list
// file.
package pricing

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/adapter/catalog/presets"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/routing"
)

// Prices finds the price of a model. It is safe for
// concurrent use; Set* swap a source at once.
type Prices struct {
	overrides atomic.Pointer[map[string]toll.Price]
	config    atomic.Pointer[toll.Catalog]
	synced    atomic.Pointer[toll.Catalog]
	presets   atomic.Pointer[toll.Catalog]
	models    atomic.Pointer[[]routes.PresetModel]
	litellm   atomic.Pointer[toll.Catalog]
	fallback  atomic.Pointer[toll.Price]
	cny       atomic.Uint64 // math.Float64bits of the yuan per dollar
}

// New returns prices with no source.
func New() *Prices {
	p := &Prices{}
	empty := map[string]toll.Price{}
	p.overrides.Store(&empty)
	return p
}

// SetModels replaces the prices kept in the database.
func (p *Prices) SetModels(models []routing.Model) {
	m := make(map[string]toll.Price, len(models))
	for _, model := range models {
		if model.Price != nil {
			m[strings.ToLower(model.Name)] = *model.Price
		}
	}
	p.overrides.Store(&m)
}

// SetCatalog replaces the configured catalog.
func (p *Prices) SetCatalog(entries []toll.Entry) error {
	c, err := toll.NewCatalog(entries)
	if err != nil {
		return err
	}
	p.config.Store(c)
	return nil
}

// SetSynced replaces the synced price list; nil entries remove it.
func (p *Prices) SetSynced(entries []toll.Entry) error {
	if entries == nil {
		p.synced.Store(nil)
		return nil
	}
	c, err := toll.NewCatalog(entries)
	if err != nil {
		return err
	}
	p.synced.Store(c)
	return nil
}

// SetPresets replaces the built-in models of the provider presets,
// whose prices are in US dollars.
func (p *Prices) SetPresets(models []routes.PresetModel) error {
	c, err := toll.NewCatalog(presets.Entries(models))
	if err != nil {
		return fmt.Errorf("model presets: %w", err)
	}
	p.presets.Store(c)
	p.models.Store(&models)
	return nil
}

// Models returns the built-in models of the provider presets.
func (p *Prices) Models() []routes.PresetModel {
	if m := p.models.Load(); m != nil {
		return *m
	}
	return nil
}

// LoadLiteLLM replaces the imported price list with the file at path, a
// copy of LiteLLM's model_prices_and_context_window.json. An empty path
// removes it. It returns how many models it imported.
func (p *Prices) LoadLiteLLM(path string) (int, error) {
	if path == "" {
		p.litellm.Store(nil)
		return 0, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	entries, _, err := toll.ImportLiteLLM(f)
	if err != nil {
		return 0, fmt.Errorf("litellm prices %s: %w", path, err)
	}
	c, err := toll.NewCatalog(entries)
	if err != nil {
		return 0, err
	}
	p.litellm.Store(c)
	return len(entries), nil
}

// SetFallback sets the price of models no source prices; nil leaves them
// unpriced.
func (p *Prices) SetFallback(price *toll.Price) { p.fallback.Store(price) }

// SetCNYPerUSD sets the yuan per dollar of pricing.cny_per_usd; zero
// or less goes back to the built-in rate.
func (p *Prices) SetCNYPerUSD(rate float64) {
	if rate <= 0 {
		rate = 0
	}
	p.cny.Store(math.Float64bits(rate))
}

// CNYPerUSD returns the yuan per dollar that converts prices and
// balances, presets.DefaultCNYPerUSD unless one was set.
func (p *Prices) CNYPerUSD() float64 {
	if r := math.Float64frombits(p.cny.Load()); r > 0 {
		return r
	}
	return presets.DefaultCNYPerUSD
}

// Fallback returns the fallback price, or nil.
func (p *Prices) Fallback() *toll.Price { return p.fallback.Load() }

// Resolve is Lookup that falls back to the fallback price, which it
// reports. found is false when neither prices the model.
func (p *Prices) Resolve(model, preset string, at time.Time) (price toll.Price, found, fallback bool) {
	if price, ok := p.Lookup(model, preset, at); ok {
		return price, true, false
	}
	if fb := p.fallback.Load(); fb != nil {
		return *fb, true, true
	}
	return toll.Price{}, false, false
}

// Lookup returns the price of an upstream model of a provider preset. It
// tries the model's name, then "<preset>/<model>" for price lists that
// prefix names with the provider. The built-in presets, checked against
// the vendors' pages, price the vendor's own models before the synced
// list; their other models come after it.
func (p *Prices) Lookup(model, preset string, at time.Time) (toll.Price, bool) {
	price, _, ok := p.Find(model, preset, at)
	return price, ok
}

// Find is Lookup that names the source of the price, one of the
// routes.Price* names. Of the prices kept in the database, one named
// "<preset>/<model>" wins over the one of the model anywhere.
func (p *Prices) Find(model, preset string, at time.Time) (toll.Price, string, bool) {
	names, own := []string{model}, []string(nil)
	if preset != "" {
		own = []string{preset + "/" + model}
		names = append(names, own[0])
	}
	overrides := *p.overrides.Load()
	for _, name := range slices.Backward(names) {
		if price, ok := overrides[strings.ToLower(name)]; ok {
			return price, routes.PriceCustom, true
		}
	}
	for _, src := range []struct {
		name  string
		c     *toll.Catalog
		names []string
	}{
		{routes.PriceCatalogFile, p.config.Load(), names},
		{routes.PricePreset, p.presets.Load(), own},
		{routes.PriceSynced, p.synced.Load(), names},
		{routes.PricePreset, p.presets.Load(), names[:1]},
		{routes.PriceLiteLLM, p.litellm.Load(), names},
	} {
		if src.c == nil {
			continue
		}
		for _, name := range src.names {
			if price, ok := src.c.Lookup(name, at); ok {
				return price, src.name, true
			}
		}
	}
	return toll.Price{}, "", false
}
