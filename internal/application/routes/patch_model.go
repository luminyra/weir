package routes

import (
	"context"
	"errors"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
)

// PatchModel changes the settings of the model Name that Patch sets,
// keeping the others; a price is replaced, not merged. A model without
// settings starts empty. The patch may be applied more than once.
type PatchModel struct {
	changes.Actor
	Name  string
	Patch Patch
}

// Validate checks that there is a patch, and reads its fields before the
// transaction.
func (c PatchModel) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type patchModel struct{ s *Service }

func (h patchModel) Handle(ctx context.Context, in PatchModel) (routing.Model, error) {
	m, err := h.s.Repo.Model(ctx, in.Name)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return m, err
	}
	m.Name = in.Name
	present, err := in.Patch.Fields()
	if err != nil {
		return m, err
	}
	set := ModelSettings{Price: m.Price, ContextWindow: m.ContextWindow, MaxOutputTokens: m.MaxOutputTokens}
	if present["price"] {
		set.Price = nil
	}
	if err := in.Patch.Apply(&set); err != nil {
		return m, err
	}
	m.Price, m.ContextWindow, m.MaxOutputTokens = set.Price, set.ContextWindow, set.MaxOutputTokens
	return m, h.s.saveModel(ctx, in.By, "update", &m)
}
