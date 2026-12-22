package mcp

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// GrantTools lets an application use tools of a server, both by ID or
// name, in place of those it was granted before.
type GrantTools struct {
	changes.Actor
	Server, Application string
	// Tools are the server's names of its tools, or "*" alone for all.
	Tools []string
}

// Validate checks the tools.
func (c GrantTools) Validate() error { return (&mcp.Grant{Tools: c.Tools}).Validate() }

type grantTools struct{ s *Servers }

func (h grantTools) Handle(ctx context.Context, in GrantTools) (mcp.Grant, error) {
	srv, err := h.s.Get(ctx, in.Server)
	if err != nil {
		return mcp.Grant{}, err
	}
	a, err := h.s.Repo.Application(ctx, in.Application)
	if err != nil {
		return mcp.Grant{}, err
	}
	g := mcp.Grant{Server: srv.ID, Application: a.ID, Tools: in.Tools}
	if err := h.s.Repo.PutMCPGrant(ctx, &g); err != nil {
		return mcp.Grant{}, err
	}
	changes.Raise(ctx, in.By, "grant", "mcp_server", srv.ID.String(), map[string]any{"name": srv.Name, "application": a.ID.String(), "tools": g.Tools})
	return g, nil
}
