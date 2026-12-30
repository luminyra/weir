package weir

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/luminyra/toll"
)

// UsageQuery selects a period, grouping and optional session for the
// application. Zero times leave the server's defaults (the last 30 days).
// By defaults to day. Split adds a second dimension.
type UsageQuery struct {
	From, To  time.Time
	By, Split string
	Session   string
}

// MemberUsageQuery selects the signed-in member's requests.
type MemberUsageQuery struct {
	From, To  time.Time
	By, Split string
	Session   string
	Project   string
}

// EndUserUsageQuery selects requests that named an end user. Resource
// requires EndUser. Only grouping by end_user (the default) takes a page.
type EndUserUsageQuery struct {
	From, To  time.Time
	By, Split string
	EndUser   string
	Resource  string
	Limit     int
	After     string
}

// UsageSummary totals one page. To continue, set After to Next and use
// the same period and filters. DailyLimit is zero without a resource cap.
type UsageSummary struct {
	From          time.Time   `json:"from"`
	To            time.Time   `json:"to"`
	Rows          []UsageRow  `json:"rows"`
	TotalCost     toll.Amount `json:"total_cost"`
	TotalRequests int64       `json:"total_requests"`
	Next          string      `json:"next"`
	Resource      string      `json:"resource"`
	DailyLimit    toll.Amount `json:"daily_limit"`
}

// UsageRow describes a group and optional split. EstimatedCost is part of
// Cost. UnknownRequests counts requests whose costs are still unknown.
type UsageRow struct {
	Group            string      `json:"group"`
	Name             string      `json:"name"`
	Split            string      `json:"split"`
	SplitName        string      `json:"split_name"`
	Requests         int64       `json:"requests"`
	Errors           int64       `json:"errors"`
	InputTokens      int64       `json:"input_tokens"`
	CacheReadTokens  int64       `json:"cache_read_tokens"`
	CacheWriteTokens int64       `json:"cache_write_tokens"`
	OutputTokens     int64       `json:"output_tokens"`
	AudioTokens      int64       `json:"audio_tokens"`
	AudioSeconds     int64       `json:"audio_seconds"`
	Characters       int64       `json:"characters"`
	ImageTokens      int64       `json:"image_tokens"`
	OutputImages     int64       `json:"output_images"`
	WebSearchCalls   int64       `json:"web_search_calls"`
	Cost             toll.Amount `json:"cost"`
	EstimatedCost    toll.Amount `json:"estimated_cost"`
	UnknownRequests  int64       `json:"unknown_requests"`
	TTFTP50MS        int64       `json:"ttft_p50_ms"`
	DurationP50MS    int64       `json:"duration_p50_ms"`
	DurationP95MS    int64       `json:"duration_p95_ms"`
}

// Usage reads the application linked to the ward machine. Group by day,
// model (route), key, member, project or session.
func (c *Client) Usage(ctx context.Context, q UsageQuery) (UsageSummary, error) {
	v := usageParams(q.From, q.To, q.By, q.Split)
	set(v, "session", q.Session)
	return c.summary(ctx, "/weir/v1/app/usage", v)
}

// Usage reads the signed-in member's usage, grouped by day by default.
func (m *MemberClient) Usage(ctx context.Context, q MemberUsageQuery) (UsageSummary, error) {
	v := usageParams(q.From, q.To, q.By, q.Split)
	set(v, "session", q.Session)
	set(v, "project", q.Project)
	return m.c.summary(ctx, mePath+"/usage", v)
}

// EndUserClient reads the application's end-user reports with a dedicated
// weir key. It has no member or administration operations.
type EndUserClient struct{ c *Client }

// NewEndUsers takes the application's own weir key with end_users enabled.
// Keep this credential and the cross-user results on the backend.
func NewEndUsers(cfg ClientConfig) (*EndUserClient, error) {
	c, err := New(cfg)
	if err != nil {
		return nil, err
	}
	return &EndUserClient{c}, nil
}

// Usage groups by end_user, day or model. Split can be day or model.
func (e *EndUserClient) Usage(ctx context.Context, q EndUserUsageQuery) (UsageSummary, error) {
	if q.Resource != "" && q.EndUser == "" {
		return UsageSummary{}, fmt.Errorf("%w: resource requires end_user", ErrArgument)
	}
	if q.By != "" && q.By != "end_user" && (q.Limit != 0 || q.After != "") {
		return UsageSummary{}, fmt.Errorf("%w: only end_user grouping supports pagination", ErrArgument)
	}
	v := usageParams(q.From, q.To, q.By, q.Split)
	set(v, "end_user", q.EndUser)
	set(v, "resource", q.Resource)
	if err := page(v, q.Limit, q.After); err != nil {
		return UsageSummary{}, err
	}
	return e.c.summary(ctx, mePath+"/end-users/usage", v)
}

func set(v url.Values, name, value string) {
	if value != "" {
		v.Set(name, value)
	}
}

func page(v url.Values, limit int, after string) error {
	if limit < 0 {
		return fmt.Errorf("%w: negative limit", ErrArgument)
	}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	set(v, "after", after)
	return nil
}

func usageParams(from, to time.Time, by, split string) url.Values {
	v := url.Values{}
	if !from.IsZero() {
		v.Set("from", from.UTC().Format(time.RFC3339Nano))
	}
	if !to.IsZero() {
		v.Set("to", to.UTC().Format(time.RFC3339Nano))
	}
	set(v, "by", by)
	set(v, "split", split)
	return v
}

func withQuery(path string, v url.Values) string {
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

func (c *Client) summary(ctx context.Context, path string, v url.Values) (UsageSummary, error) {
	// Distinguish absent totals from a valid page with no requests.
	var wire struct {
		UsageSummary
		TotalCost     *toll.Amount `json:"total_cost"`
		TotalRequests *int64       `json:"total_requests"`
	}
	if err := c.json(ctx, http.MethodGet, withQuery(path, v), nil, &wire); err != nil {
		return UsageSummary{}, err
	}
	if wire.Rows == nil || wire.TotalCost == nil || wire.TotalRequests == nil {
		return UsageSummary{}, fmt.Errorf("%w: incomplete usage report", ErrUnexpected)
	}
	out := wire.UsageSummary
	out.TotalCost, out.TotalRequests = *wire.TotalCost, *wire.TotalRequests
	// An older server might silently ignore a resource filter. Never treat
	// the resulting cross-resource usage as that of the requested resource.
	if out.Resource != v.Get("resource") || out.From.IsZero() || out.To.IsZero() {
		return UsageSummary{}, fmt.Errorf("%w: usage period or resource", ErrUnexpected)
	}
	cost, requests := out.TotalCost, out.TotalRequests
	for _, row := range out.Rows {
		if row.Cost < 0 || row.Cost > cost || row.Requests < 0 || row.Requests > requests {
			return UsageSummary{}, fmt.Errorf("%w: usage row exceeds totals", ErrUnexpected)
		}
		cost -= row.Cost
		requests -= row.Requests
	}
	if cost != 0 || requests != 0 {
		return UsageSummary{}, fmt.Errorf("%w: inconsistent usage totals", ErrUnexpected)
	}
	return out, nil
}
