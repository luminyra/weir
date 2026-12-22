package mcp

import (
	"context"
	"net/url"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// UpdateServer applies Patch to the server Ref names, by ID or name:
// headers the patch sets are replaced, not merged. The patch may be
// applied more than once.
type UpdateServer struct {
	changes.Actor
	Ref   string
	Patch Patch
}

// Validate checks that there is a patch, and reads its fields before the
// transaction.
func (c UpdateServer) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type updateServer struct{ s *Servers }

func (h updateServer) Handle(ctx context.Context, in UpdateServer) (mcp.Server, error) {
	srv, err := h.s.Get(ctx, in.Ref)
	if err != nil {
		return mcp.Server{}, err
	}
	present, err := in.Patch.Fields()
	if err != nil {
		return mcp.Server{}, err
	}
	before := srv
	if present["headers"] {
		srv.Headers = nil
	}
	if err := in.Patch.Apply(&srv); err != nil {
		return mcp.Server{}, err
	}
	srv.ID, srv.CreatedAt = before.ID, before.CreatedAt
	if (before.Token != "" && !present["token"] || len(before.Headers) > 0 && !present["headers"]) && origin(before.URL) != origin(srv.URL) {
		return mcp.Server{}, domain.Invalid("url", "leads to another host: send the token and the headers again with it, or empty ones")
	}
	if err := h.s.check(&srv); err != nil {
		return mcp.Server{}, err
	}
	if err := h.s.Repo.UpdateMCPServer(ctx, &srv); err != nil {
		return mcp.Server{}, err
	}
	changes.Raise(ctx, in.By, "update", "mcp_server", srv.ID.String(), detail(srv))
	return srv, nil
}

// origin is the scheme and host of a URL.
func origin(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
