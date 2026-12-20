package routes

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/routing"
)

// CreateRoute adds Route, whose targets must name providers or routes
// that exist.
type CreateRoute struct {
	changes.Actor
	Route routing.Route
}

type createRoute struct{ s *Service }

func (h createRoute) Handle(ctx context.Context, in CreateRoute) (routing.Route, error) {
	rt := in.Route
	if err := h.s.check(ctx, &rt, ""); err != nil {
		return rt, err
	}
	if err := h.s.Repo.CreateRoute(ctx, &rt); err != nil {
		return rt, err
	}
	changes.Raise(ctx, in.By, "create", "route", rt.ID.String(), routeDetail(rt))
	return rt, nil
}
