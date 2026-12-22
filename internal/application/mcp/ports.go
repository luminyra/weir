// Package mcp manages the MCP servers whose tools weir offers, grants
// them to applications, and keeps the catalog of the tools they have.
package mcp

import (
	"context"
	"encoding/json/jsontext"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// Repository keeps servers, grants and the call log. *persistence.Store
// implements it.
type Repository interface {
	MCPServer(ctx context.Context, id uuid.UUID) (mcp.Server, error)
	MCPServerByName(ctx context.Context, name string) (mcp.Server, error)
	MCPServersPage(ctx context.Context, q page.Query) (page.Page[mcp.Server], error)
	CreateMCPServer(ctx context.Context, s *mcp.Server) error
	UpdateMCPServer(ctx context.Context, s *mcp.Server) error
	// DeleteMCPServer deletes a server and its grants.
	DeleteMCPServer(ctx context.Context, id uuid.UUID) error
	// MCPServerGrants lists the grants of one server.
	MCPServerGrants(ctx context.Context, server uuid.UUID) ([]mcp.Grant, error)
	// PutMCPGrant sets the grant of a server to an application.
	PutMCPGrant(ctx context.Context, g *mcp.Grant) error
	DeleteMCPGrant(ctx context.Context, server, application uuid.UUID) error
	MCPCallsPage(ctx context.Context, f CallFilter, q page.Query) (page.Page[mcp.Call], error)
	// Application finds an application by ID or name.
	Application(ctx context.Context, ref string) (app.Application, error)
}

// CallFilter narrows the call log.
type CallFilter struct {
	Application, Member *uuid.UUID
	// Server is a server's name.
	Server, Outcome string
}

// Directory finds members by ID or name.
type Directory interface {
	Member(ctx context.Context, ref string) (access.Member, error)
}

// Client speaks MCP with servers. *mcpclient.Client implements it.
type Client interface {
	Tools(ctx context.Context, s mcp.Server) (mcp.Listing, error)
	// Call calls a tool. Its error has a Refusal method when the server
	// refused the call in words meant for the caller.
	Call(ctx context.Context, s mcp.Server, scope string, t mcp.Tool, args jsontext.Value, progress func(done, total float64)) (mcp.Result, error)
	// Forget drops what the client remembers of the servers keep does not
	// report.
	Forget(keep func(uuid.UUID) bool)
}

// Changes commits changes. *changes.Service implements it.
type Changes interface {
	// Commit is the transaction layer of a command: it runs the command
	// in a transaction, audits the changes it raised with changes.Raise
	// in the same transaction and spreads them after the commit.
	Commit() writ.Middleware
}

// Patch is a partial change from a request.
type Patch interface {
	// Fields reports the top-level fields the change sets.
	Fields() (map[string]bool, error)
	// Apply sets those fields on v.
	Apply(v any) error
}
