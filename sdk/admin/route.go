package admin

import (
	"context"
	"net/http"
)

func (c *Client) ListRoutes(ctx context.Context, q PageQuery) (Page[Route], error) {
	return page[Route](ctx, c, http.MethodGet, query(path("routes"), q, nil), "routes", nil)
}

func (c *Client) GetRoute(ctx context.Context, id string) (Route, error) {
	return get[Route](ctx, c, path("routes", id))
}

func (c *Client) CreateRoute(ctx context.Context, in CreateRouteRequest) (Route, error) {
	return request[Route](ctx, c, http.MethodPost, path("routes"), in, http.StatusCreated)
}

func (c *Client) UpdateRoute(ctx context.Context, id string, in RoutePatch) (Route, error) {
	return request[Route](ctx, c, http.MethodPatch, path("routes", id), in, http.StatusOK)
}

func (c *Client) DeleteRoute(ctx context.Context, id string) error {
	return c.remove(ctx, path("routes", id))
}

func (c *Client) RouteStatus(ctx context.Context, id string) (RouteStatus, error) {
	return get[RouteStatus](ctx, c, path("routes", id, "status"))
}

func (c *Client) ListModels(ctx context.Context, q PageQuery) (Page[Model], error) {
	return page[Model](ctx, c, http.MethodGet, query(path("models"), q, nil), "models", nil)
}

func (c *Client) UnpricedModels(ctx context.Context) ([]UnpricedTarget, error) {
	return list[UnpricedTarget](ctx, c, http.MethodGet, path("models", "unpriced"), "targets", nil)
}

func (c *Client) PutModel(ctx context.Context, name string, in ModelSettings) (Model, error) {
	return request[Model](ctx, c, http.MethodPut, path("models", name), in, http.StatusOK)
}

func (c *Client) UpdateModel(ctx context.Context, name string, in ModelPatch) (Model, error) {
	return request[Model](ctx, c, http.MethodPatch, path("models", name), in, http.StatusOK)
}

func (c *Client) DeleteModel(ctx context.Context, name string) error {
	return c.remove(ctx, path("models", name))
}

func (c *Client) CatalogStatus(ctx context.Context) (CatalogStatus, error) {
	return get[CatalogStatus](ctx, c, path("catalog"))
}

func (c *Client) SyncCatalog(ctx context.Context) ([]SyncReport, error) {
	return list[SyncReport](ctx, c, http.MethodPost, path("catalog", "sync"), "sources", nil)
}

func (c *Client) CatalogModel(ctx context.Context, name string) (ModelView, error) {
	return get[ModelView](ctx, c, path("catalog", "models", name))
}
