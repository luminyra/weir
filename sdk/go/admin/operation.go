package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	weir "github.com/luminyra/weir/sdk/go"
)

func (c *Client) Status(ctx context.Context) (Status, error) {
	return get[Status](ctx, c, path("status"))
}

func (c *Client) GatewayStatus(ctx context.Context) (GatewayStatus, error) {
	return get[GatewayStatus](ctx, c, path("gateways"))
}

func (c *Client) PublishGateway(ctx context.Context, in PublishRequest) error {
	return c.gateway(ctx, "publish", in)
}

func (c *Client) RollbackGateway(ctx context.Context, in RollbackRequest) error {
	return c.gateway(ctx, "rollback", in)
}

func (c *Client) DrainGateway(ctx context.Context, in DrainRequest) error {
	return c.gateway(ctx, "drain", in)
}

func (c *Client) gateway(ctx context.Context, action string, in any) error {
	r, err := request[struct {
		OK bool `json:"ok"`
	}](ctx, c, http.MethodPost, path("gateways", action), in, http.StatusOK)
	if err == nil && !r.OK {
		return fmt.Errorf("%w: gateway did not acknowledge %s", weir.ErrUnexpected, action)
	}
	return err
}

func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

func (c *Client) Usage(ctx context.Context, q UsageQuery) (weir.UsageSummary, error) {
	p := query(path("usage"), q.PageQuery, url.Values{
		"from": {timestamp(q.From)}, "to": {timestamp(q.To)}, "by": {q.By}, "split": {q.Split},
		"member": {q.Member}, "application": {q.Application}, "project": {q.Project},
		"session": {q.Session}, "end_user": {q.EndUser},
	})
	return get[weir.UsageSummary](ctx, c, p)
}

func (c *Client) RecentUsage(ctx context.Context, q RecentUsageQuery) (Page[UsageRecord], error) {
	p := query(path("usage", "recent"), q.PageQuery, url.Values{
		"from": {timestamp(q.From)}, "to": {timestamp(q.To)},
		"member": {q.Member}, "application": {q.Application}, "project": {q.Project},
		"session": {q.Session}, "end_user": {q.EndUser}, "trace_id": {q.TraceID},
	})
	return page[UsageRecord](ctx, c, http.MethodGet, p, "requests", nil)
}

func (c *Client) AuditLog(ctx context.Context, q AuditQuery) (Page[AuditEntry], error) {
	p := query(path("audit"), q.PageQuery, url.Values{
		"from": {timestamp(q.From)}, "to": {timestamp(q.To)},
		"actor": {q.Actor}, "action": {q.Action}, "resource": {q.Resource},
	})
	return page[AuditEntry](ctx, c, http.MethodGet, p, "entries", nil)
}

func (c *Client) Capacity(ctx context.Context) (Capacity, error) {
	return get[Capacity](ctx, c, path("capacity"))
}

func (c *Client) RecentRouting(ctx context.Context, route string) (RecentRouting, error) {
	return get[RecentRouting](ctx, c, query(path("routing", "recent"), PageQuery{}, url.Values{"route": {route}}))
}
