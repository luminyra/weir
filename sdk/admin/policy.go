package admin

import (
	"context"
	"net/http"
)

func (c *Client) ListPolicies(ctx context.Context, q PageQuery) (Page[Policy], error) {
	return page[Policy](ctx, c, http.MethodGet, query(path("safety-policies"), q, nil), "policies", nil)
}

func (c *Client) GetPolicy(ctx context.Context, id string) (Policy, error) {
	return get[Policy](ctx, c, path("safety-policies", id))
}

func (c *Client) CreatePolicy(ctx context.Context, in CreatePolicyRequest) (Policy, error) {
	return request[Policy](ctx, c, http.MethodPost, path("safety-policies"), in, http.StatusCreated)
}

func (c *Client) UpdatePolicy(ctx context.Context, id string, in PolicyPatch) (Policy, error) {
	return request[Policy](ctx, c, http.MethodPatch, path("safety-policies", id), in, http.StatusOK)
}

func (c *Client) DeletePolicy(ctx context.Context, id string) error {
	return c.remove(ctx, path("safety-policies", id))
}

func (c *Client) ListAlerts(ctx context.Context, q PageQuery) (Page[Alert], error) {
	return page[Alert](ctx, c, http.MethodGet, query(path("alerts"), q, nil), "endpoints", nil)
}

func (c *Client) GetAlert(ctx context.Context, id string) (Alert, error) {
	return get[Alert](ctx, c, path("alerts", id))
}

func (c *Client) CreateAlert(ctx context.Context, in CreateAlertRequest) (SavedAlert, error) {
	return request[SavedAlert](ctx, c, http.MethodPost, path("alerts"), in, http.StatusCreated)
}

func (c *Client) UpdateAlert(ctx context.Context, id string, in AlertPatch) (SavedAlert, error) {
	return request[SavedAlert](ctx, c, http.MethodPatch, path("alerts", id), in, http.StatusOK)
}

func (c *Client) DeleteAlert(ctx context.Context, id string) error {
	return c.remove(ctx, path("alerts", id))
}

func (c *Client) TestAlert(ctx context.Context, id string) (AlertTestResult, error) {
	return request[AlertTestResult](ctx, c, http.MethodPost, path("alerts", id, "test"), nil, http.StatusOK)
}

func (c *Client) TestPolicy(ctx context.Context, id string, in PolicyTest) (PolicyTestResult, error) {
	return request[PolicyTestResult](ctx, c, http.MethodPost, path("safety-policies", id, "test"), in, http.StatusOK)
}
