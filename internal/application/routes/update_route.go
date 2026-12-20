package routes

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
)

// UpdateRoute applies Patch to the route Ref names, by ID or name.
// Targets the patch sets are replaced, not merged; sticky alone sets the
// stickiness too. A route that other routes target keeps its name. The
// patch may be applied more than once.
type UpdateRoute struct {
	changes.Actor
	Ref   string
	Patch Patch
}

// Validate checks that there is a patch, and reads its fields before the
// transaction.
func (c UpdateRoute) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type updateRoute struct{ s *Service }

func (h updateRoute) Handle(ctx context.Context, in UpdateRoute) (routing.Route, error) {
	rt, err := h.s.Get(ctx, in.Ref)
	if err != nil {
		return rt, err
	}
	id, created, was := rt.ID, rt.CreatedAt, rt.Name
	present, err := in.Patch.Fields()
	if err != nil {
		return rt, err
	}
	if present["targets"] {
		rt.Targets = nil
	}
	if present["rewrite"] {
		rt.Rewrite = nil
	}
	if present["sticky"] && !present["stickiness"] {
		rt.Stickiness = "" // taken from sticky
	}
	if err := in.Patch.Apply(&rt); err != nil {
		return rt, err
	}
	rt.ID, rt.CreatedAt = id, created
	if err := h.s.check(ctx, &rt, was); err != nil {
		return rt, err
	}
	if err := h.s.Repo.UpdateRoute(ctx, &rt); err != nil {
		return rt, err
	}
	changes.Raise(ctx, in.By, "update", "route", rt.ID.String(), routeDetail(rt))
	return rt, nil
}
