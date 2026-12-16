package routes

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// PresetModel is a built-in model of a provider preset.
type PresetModel struct {
	Preset string `json:"preset"`
	Model  string `json:"model"`
	// Route names the route ApplyPresets creates for the model.
	Route string `json:"route"`
	// Kind is the route kind: empty for chat, embedding or rerank.
	Kind string    `json:"kind,omitempty"`
	Info ModelInfo `json:"info"`
	// Price is the vendor's price in US dollars; nil when weir has none.
	Price *toll.Price `json:"price,omitempty"`
	// Currency is the currency the vendor bills in. For CNY, Listed is
	// the yuan price that Price converts.
	Currency string      `json:"currency"`
	Listed   *toll.Price `json:"listed_price,omitempty"`
	// Source is the vendor's pricing page; Checked the day the price was
	// checked against it.
	Source  string `json:"source"`
	Checked string `json:"checked"`
}

// PresetView is a built-in model with the price weir charges for it now,
// which an admin's price, the configured catalog or a synced price list
// may override.
type PresetView struct {
	PresetModel
	Charged *toll.Price `json:"charged,omitempty"`
	// PriceSource names where Charged comes from: custom, catalog_file,
	// synced, preset or litellm_file.
	PriceSource string `json:"price_source,omitempty"`
	// Routes are the routes that already target the model on a provider
	// of the preset.
	Routes []string `json:"routes,omitempty"`
}

// PresetModels lists the built-in models, of one preset when preset is
// set.
func (s *Service) PresetModels(ctx context.Context, preset string) ([]PresetView, error) {
	out := []PresetView{}
	if s.Presets == nil {
		return out, nil
	}
	rts, err := s.Repo.Routes(ctx)
	if err != nil {
		return nil, err
	}
	provs, err := s.Repo.Providers(ctx)
	if err != nil {
		return nil, err
	}
	presetOf := map[string]string{}
	for _, p := range provs {
		presetOf[strings.ToLower(p.Name)] = p.Preset
	}
	for _, m := range s.Presets.Models() {
		if preset != "" && !strings.EqualFold(m.Preset, preset) {
			continue
		}
		v := PresetView{PresetModel: m}
		if s.Prices != nil {
			if price, src, ok := s.Prices.Find(m.Model, m.Preset, s.now()); ok {
				v.Charged, v.PriceSource = &price, src
			}
		}
		for _, rt := range rts {
			if slices.ContainsFunc(rt.Targets, func(t routing.Target) bool {
				return strings.EqualFold(t.Model, m.Model) && presetOf[strings.ToLower(t.Provider)] == m.Preset
			}) {
				v.Routes = append(v.Routes, rt.Name)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// ApplyPresets is a request to create the preset routes of a provider.
type ApplyPresets struct {
	// Provider names the provider the routes target.
	Provider string `json:"provider"`
	// Models are the preset's models to route; empty routes them all.
	Models []string `json:"models,omitempty"`
}

// PresetSkip is a preset route ApplyPresets did not create, and why.
type PresetSkip struct {
	Model  string `json:"model"`
	Route  string `json:"route,omitempty"`
	Reason string `json:"reason"`
}

// AppliedPresets is what ApplyPresets did.
type AppliedPresets struct {
	Created []routing.Route `json:"created"`
	Skipped []PresetSkip    `json:"skipped,omitempty"`
}

// ApplyPresets creates a route for each chosen built-in model of the
// provider's preset, each with the provider's model as its one target.
// It skips a model whose route name is taken.
func (s *Service) ApplyPresets(ctx context.Context, actor access.Actor, req ApplyPresets) (AppliedPresets, error) {
	out := AppliedPresets{Created: []routing.Route{}}
	provs, err := s.Repo.Providers(ctx)
	if err != nil {
		return out, err
	}
	i := slices.IndexFunc(provs, func(p upstream.Provider) bool { return strings.EqualFold(p.Name, req.Provider) })
	if i < 0 {
		return out, domain.Invalid("provider", "names no provider")
	}
	prov := provs[i]
	if prov.Preset == "" {
		return out, domain.Invalid("provider", "has no preset, so weir has no models for it")
	}
	var models []PresetModel
	if s.Presets != nil {
		for _, m := range s.Presets.Models() {
			if m.Preset == prov.Preset {
				models = append(models, m)
			}
		}
	}
	chosen := models
	if len(req.Models) > 0 {
		chosen = nil
		for _, name := range req.Models {
			j := slices.IndexFunc(models, func(m PresetModel) bool { return strings.EqualFold(m.Model, name) })
			if j < 0 {
				out.Skipped = append(out.Skipped, PresetSkip{Model: name, Reason: "not a model of preset " + prov.Preset})
				continue
			}
			chosen = append(chosen, models[j])
		}
	}
	if len(chosen) == 0 && len(out.Skipped) == 0 {
		return out, domain.Invalid("provider", "preset "+prov.Preset+" has no built-in models")
	}
	for _, m := range chosen {
		rt := routing.Route{Name: m.Route, Kind: m.Kind, Targets: []routing.Target{{Provider: prov.Name, Model: m.Model}}}
		if _, err := s.Get(ctx, rt.Name); err == nil {
			out.Skipped = append(out.Skipped, PresetSkip{Model: m.Model, Route: rt.Name, Reason: "a route of that name exists"})
			continue
		} else if !errors.Is(err, domain.ErrNotFound) {
			return out, err
		}
		created, err := s.Create(ctx, actor, rt)
		if errors.Is(err, domain.ErrInvalid) {
			out.Skipped = append(out.Skipped, PresetSkip{Model: m.Model, Route: rt.Name, Reason: err.Error()})
			continue
		}
		if err != nil {
			return out, err
		}
		out.Created = append(out.Created, created)
	}
	return out, nil
}
