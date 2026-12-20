package routes

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
)

// DeleteRoute deletes the route Ref names, by ID or name, unless another
// route targets it.
type DeleteRoute struct {
	changes.Actor
	Ref string
}

type deleteRoute struct{ s *Service }

func (h deleteRoute) Handle(ctx context.Context, in DeleteRoute) (struct{}, error) {
	rt, err := h.s.Get(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	list, err := h.s.Repo.Routes(ctx)
	if err != nil {
		return struct{}{}, err
	}
	if by := targetedBy(list, rt.Name); by != "" {
		return struct{}{}, domain.Invalid("route", "route "+by+" targets route "+rt.Name+"; change that target first")
	}
	if err := h.s.Repo.DeleteRoute(ctx, rt.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "route", rt.ID.String(), map[string]any{"name": rt.Name})
	return struct{}{}, nil
}
