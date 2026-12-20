package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteProvider deletes the provider Ref names, by ID or name, with its
// credentials.
type DeleteProvider struct {
	changes.Actor
	Ref string
}

type deleteProvider struct{ s *Service }

func (h deleteProvider) Handle(ctx context.Context, in DeleteProvider) (struct{}, error) {
	p, err := h.s.provider(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteProvider(ctx, p.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "provider", p.ID.String(), map[string]any{"name": p.Name})
	return struct{}{}, nil
}
