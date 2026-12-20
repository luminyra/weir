package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteProxy deletes the pool proxy Ref names, by ID or name, which no
// provider may use.
type DeleteProxy struct {
	changes.Actor
	Ref string
}

type deleteProxy struct{ s *Service }

func (h deleteProxy) Handle(ctx context.Context, in DeleteProxy) (struct{}, error) {
	p, err := h.s.proxy(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteProxy(ctx, p.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "proxy", p.ID.String(), map[string]any{"name": p.Name})
	return struct{}{}, nil
}
