package mcp

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// RevokeTools takes all the tools of a server away from an application,
// both named by ID or name.
type RevokeTools struct {
	changes.Actor
	Server, Application string
}

type revokeTools struct{ s *Servers }

func (h revokeTools) Handle(ctx context.Context, in RevokeTools) (struct{}, error) {
	srv, err := h.s.Get(ctx, in.Server)
	if err != nil {
		return struct{}{}, err
	}
	a, err := h.s.Repo.Application(ctx, in.Application)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteMCPGrant(ctx, srv.ID, a.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "revoke", "mcp_server", srv.ID.String(), map[string]any{"name": srv.Name, "application": a.ID.String()})
	return struct{}{}, nil
}
