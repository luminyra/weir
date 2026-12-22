package mcp

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// CreateServer adds an MCP server.
type CreateServer struct {
	changes.Actor
	Server mcp.Server
}

// Validate checks the server.
func (c CreateServer) Validate() error { return c.Server.Validate() }

type createServer struct{ s *Servers }

func (h createServer) Handle(ctx context.Context, in CreateServer) (mcp.Server, error) {
	srv := in.Server
	if err := h.s.check(&srv); err != nil {
		return mcp.Server{}, err
	}
	if err := h.s.Repo.CreateMCPServer(ctx, &srv); err != nil {
		return mcp.Server{}, err
	}
	changes.Raise(ctx, in.By, "create", "mcp_server", srv.ID.String(), detail(srv))
	return srv, nil
}
