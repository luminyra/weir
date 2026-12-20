package alerting

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteEndpoint deletes the alert endpoint Ref names, by ID or name.
type DeleteEndpoint struct {
	changes.Actor
	Ref string
}

type deleteEndpoint struct{ s *Endpoints }

func (h deleteEndpoint) Handle(ctx context.Context, in DeleteEndpoint) (struct{}, error) {
	e, err := h.s.endpoint(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteAlertEndpoint(ctx, e.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "alert", e.ID.String(), map[string]any{"name": e.Name})
	return struct{}{}, nil
}
