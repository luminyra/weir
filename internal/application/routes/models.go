package routes

import (
	"context"
	"errors"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
)

// ModelSettings are what an admin sets for a model.
type ModelSettings struct {
	Price           *toll.Price `json:"price"`
	ContextWindow   int         `json:"context_window"`
	MaxOutputTokens int         `json:"max_output_tokens"`
}

// Models lists model settings by name.
func (s *Service) Models(ctx context.Context, q page.Query) (page.Page[routing.Model], error) {
	return s.Repo.ModelsPage(ctx, q)
}

// Unpriced lists the served targets whose models no price source prices.
func (s *Service) Unpriced() []UnpricedTarget {
	list := s.Runtime.Unpriced(s.now())
	if list == nil {
		list = []UnpricedTarget{}
	}
	return list
}

// PutModel replaces a model's settings.
func (s *Service) PutModel(ctx context.Context, actor access.Actor, name string, set ModelSettings) (routing.Model, error) {
	m := routing.Model{Name: name, Price: set.Price, ContextWindow: set.ContextWindow, MaxOutputTokens: set.MaxOutputTokens}
	return m, s.saveModel(ctx, actor, "put", &m)
}

// PatchModel changes the settings the patch sets, keeping the others; a
// price is replaced, not merged. A model without settings starts empty.
func (s *Service) PatchModel(ctx context.Context, actor access.Actor, name string, patch Patch) (routing.Model, error) {
	m, err := s.Repo.Model(ctx, name)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return m, err
	}
	m.Name = name
	present, err := patch.Fields()
	if err != nil {
		return m, err
	}
	set := ModelSettings{Price: m.Price, ContextWindow: m.ContextWindow, MaxOutputTokens: m.MaxOutputTokens}
	if present["price"] {
		set.Price = nil
	}
	if err := patch.Apply(&set); err != nil {
		return m, err
	}
	m.Price, m.ContextWindow, m.MaxOutputTokens = set.Price, set.ContextWindow, set.MaxOutputTokens
	return m, s.saveModel(ctx, actor, "update", &m)
}

func (s *Service) saveModel(ctx context.Context, actor access.Actor, action string, m *routing.Model) error {
	if err := s.Repo.PutModel(ctx, m); err != nil {
		return err
	}
	s.Changes.Record(ctx, actor, action, "model", m.Name, map[string]any{"priced": m.Price != nil,
		"context_window": m.ContextWindow, "max_output_tokens": m.MaxOutputTokens})
	return nil
}

// DeleteModel deletes a model's settings.
func (s *Service) DeleteModel(ctx context.Context, actor access.Actor, name string) error {
	if err := s.Repo.DeleteModel(ctx, name); err != nil {
		return err
	}
	s.Changes.Record(ctx, actor, "delete", "model", name, nil)
	return nil
}
