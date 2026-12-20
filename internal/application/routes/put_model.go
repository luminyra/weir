package routes

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/routing"
)

// PutModel replaces the settings of the model Name with Settings.
type PutModel struct {
	changes.Actor
	Name     string
	Settings ModelSettings
}

type putModel struct{ s *Service }

func (h putModel) Handle(ctx context.Context, in PutModel) (routing.Model, error) {
	m := routing.Model{Name: in.Name, Price: in.Settings.Price, ContextWindow: in.Settings.ContextWindow, MaxOutputTokens: in.Settings.MaxOutputTokens}
	return m, h.s.saveModel(ctx, in.By, "put", &m)
}
