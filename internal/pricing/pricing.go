// Package pricing prices requests with toll: from the model prices kept in
// the database, then the configured catalog, then the synced LiteLLM price
// list, then an imported LiteLLM price list file.
package pricing

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/translate"
)

// Prices finds the price of a model and charges usage. It is safe for
// concurrent use; Set* swap a source at once.
type Prices struct {
	overrides atomic.Pointer[map[string]toll.Price]
	config    atomic.Pointer[toll.Catalog]
	synced    atomic.Pointer[toll.Catalog]
	litellm   atomic.Pointer[toll.Catalog]
	fallback  atomic.Pointer[toll.Price]
}

// New returns prices with no source.
func New() *Prices {
	p := &Prices{}
	empty := map[string]toll.Price{}
	p.overrides.Store(&empty)
	return p
}

// SetModels replaces the prices kept in the database.
func (p *Prices) SetModels(models []core.Model) {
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
// prefix names with the provider.
func (p *Prices) Lookup(model, preset string, at time.Time) (toll.Price, bool) {
	if price, ok := (*p.overrides.Load())[strings.ToLower(model)]; ok {
		return price, true
	}
	for _, c := range []*toll.Catalog{p.config.Load(), p.synced.Load(), p.litellm.Load()} {
		if c == nil {
			continue
		}
		if price, ok := c.Lookup(model, at); ok {
			return price, true
		}
		if preset != "" {
			if price, ok := c.Lookup(preset+"/"+model, at); ok {
				return price, true
			}
		}
	}
	return toll.Price{}, false
}

// Meter converts loom's usage into toll's meters.
func Meter(u translate.Usage) toll.Usage {
	return toll.Usage{
		toll.InputTokens:        u.Input,
		toll.CacheReadTokens:    u.CacheRead,
		toll.CacheWrite5mTokens: u.CacheWrite5m,
		toll.CacheWrite1hTokens: u.CacheWrite1h,
		toll.OutputTokens:       u.Output,
		toll.ReasoningTokens:    u.Reasoning,
		toll.Requests:           1,
	}
}

// Cost charges usage at a price. unpriced reports usage that the price
// does not cover, such as a model with no price at all.
func Cost(price toll.Price, found bool, u translate.Usage) (cost toll.Amount, unpriced bool) {
	if !found {
		return 0, !u.IsZero()
	}
	b, err := price.Charge(Meter(u), "")
	if err != nil {
		return 0, true
	}
	for _, m := range b.Unpriced {
		if m != toll.Requests && m != toll.ReasoningTokens {
			unpriced = true
		}
	}
	return b.Total, unpriced
}

// Estimate is what a request may cost at most, for a budget reservation:
// its input, guessed from the body at four bytes a token, at the input
// rate, and its output limit at the output rate.
func Estimate(price toll.Price, found bool, bodyBytes, maxTokens int) toll.Amount {
	if !found {
		return 0
	}
	u := translate.Usage{Input: int64(bodyBytes / 4), Output: int64(maxTokens)}
	b, err := price.Charge(Meter(u), "")
	if err != nil {
		return 0
	}
	return b.Total
}
