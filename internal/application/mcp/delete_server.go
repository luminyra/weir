package mcp

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteServer deletes the server Ref names, by ID or name, and its
// grants. The call log keeps its calls.
type DeleteServer struct {
	changes.Actor
	Ref string
}

type deleteServer struct{ s *Servers }

func (h deleteServer) Handle(ctx context.Context, in DeleteServer) (struct{}, error) {
	srv, err := h.s.Get(ctx, in.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteMCPServer(ctx, srv.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "mcp_server", srv.ID.String(), map[string]any{"name": srv.Name})
	return struct{}{}, nil
}
