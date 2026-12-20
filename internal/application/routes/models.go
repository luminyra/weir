package routes

import (
	"context"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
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
	return s.commands().cmd.putModel.Handle(ctx, PutModel{By: actor, Name: name, Settings: set})
}

// PatchModel changes the settings the patch sets, keeping the others; a
// price is replaced, not merged. A model without settings starts empty.
func (s *Service) PatchModel(ctx context.Context, actor access.Actor, name string, patch Patch) (routing.Model, error) {
	return s.commands().cmd.patchModel.Handle(ctx, PatchModel{By: actor, Name: name, Patch: patch})
}

// DeleteModel deletes a model's settings.
func (s *Service) DeleteModel(ctx context.Context, actor access.Actor, name string) error {
	_, err := s.commands().cmd.deleteModel.Handle(ctx, DeleteModel{By: actor, Name: name})
	return err
}

// saveModel writes a model's settings and raises the change.
func (s *Service) saveModel(ctx context.Context, actor access.Actor, action string, m *routing.Model) error {
	if err := s.Repo.PutModel(ctx, m); err != nil {
		return err
	}
	changes.Raise(ctx, actor, action, "model", m.Name, map[string]any{"priced": m.Price != nil,
		"context_window": m.ContextWindow, "max_output_tokens": m.MaxOutputTokens})
	return nil
}
