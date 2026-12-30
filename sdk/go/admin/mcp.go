package admin

import (
	"context"
	"net/http"
	"net/url"
)

func (c *Client) ListMCPServers(ctx context.Context, q PageQuery) (Page[MCPServer], error) {
	return page[MCPServer](ctx, c, http.MethodGet, query(path("mcp-servers"), q, nil), "servers", nil)
}

func (c *Client) GetMCPServer(ctx context.Context, id string) (MCPServer, error) {
	return get[MCPServer](ctx, c, path("mcp-servers", id))
}

func (c *Client) CreateMCPServer(ctx context.Context, in CreateMCPServerRequest) (MCPServer, error) {
	return request[MCPServer](ctx, c, http.MethodPost, path("mcp-servers"), in, http.StatusCreated)
}

func (c *Client) UpdateMCPServer(ctx context.Context, id string, in MCPServerPatch) (MCPServer, error) {
	return request[MCPServer](ctx, c, http.MethodPatch, path("mcp-servers", id), in, http.StatusOK)
}

func (c *Client) DeleteMCPServer(ctx context.Context, id string) error {
	return c.remove(ctx, path("mcp-servers", id))
}

func (c *Client) MCPTools(ctx context.Context, id string) (MCPTools, error) {
	return get[MCPTools](ctx, c, path("mcp-servers", id, "tools"))
}

func (c *Client) RefreshMCPTools(ctx context.Context, id string) (MCPTools, error) {
	return request[MCPTools](ctx, c, http.MethodPost, path("mcp-servers", id, "refresh"), nil, http.StatusOK)
}

func (c *Client) ListMCPGrants(ctx context.Context, id string) ([]MCPGrant, error) {
	return list[MCPGrant](ctx, c, http.MethodGet, path("mcp-servers", id, "grants"), "grants", nil)
}

func (c *Client) PutMCPGrant(ctx context.Context, id string, app string, in MCPGrantRequest) (MCPGrant, error) {
	return request[MCPGrant](ctx, c, http.MethodPut, path("mcp-servers", id, "grants", app), in, http.StatusOK)
}

func (c *Client) DeleteMCPGrant(ctx context.Context, id string, app string) error {
	return c.remove(ctx, path("mcp-servers", id, "grants", app))
}

func (c *Client) ListMCPCalls(ctx context.Context, q MCPCallQuery) (Page[MCPCall], error) {
	p := query(path("mcp-calls"), q.PageQuery, url.Values{
		"application": {q.Application}, "member": {q.Member}, "server": {q.Server}, "outcome": {q.Outcome},
	})
	return page[MCPCall](ctx, c, http.MethodGet, p, "calls", nil)
}
