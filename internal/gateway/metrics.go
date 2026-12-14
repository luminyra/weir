package gateway

import (
	"context"
	"strconv"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/luminyra/weir/internal/store"
)

// Metrics records weir's request metrics with OpenTelemetry.
type Metrics struct {
	requests metric.Int64Counter
	tokens   metric.Int64Counter
	cost     metric.Float64Counter
	duration metric.Float64Histogram
	ttft     metric.Float64Histogram
	probes   metric.Int64Counter
}

var latencyBuckets = []float64{0.1, 0.25, 0.5, 1, 2, 4, 8, 15, 30, 60, 120, 300, 600}

// NewMetrics creates the instruments.
func NewMetrics(mp metric.MeterProvider) (*Metrics, error) {
	m := mp.Meter("github.com/luminyra/weir")
	var out Metrics
	var err error
	if out.requests, err = m.Int64Counter("weir.requests", metric.WithDescription("Model requests by route, provider, model, dialects and status.")); err != nil {
		return nil, err
	}
	if out.tokens, err = m.Int64Counter("weir.tokens", metric.WithUnit("{token}"), metric.WithDescription("Tokens by provider, model, member and type.")); err != nil {
		return nil, err
	}
	if out.cost, err = m.Float64Counter("weir.cost", metric.WithUnit("USD"), metric.WithDescription("Cost of requests at provider prices, by provider, model, member and project.")); err != nil {
		return nil, err
	}
	if out.duration, err = m.Float64Histogram("weir.request.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(latencyBuckets...),
		metric.WithDescription("Time to the end of a model request.")); err != nil {
		return nil, err
	}
	if out.ttft, err = m.Float64Histogram("weir.time_to_first_byte", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(latencyBuckets...),
		metric.WithDescription("Time until the first response byte reached the client.")); err != nil {
		return nil, err
	}
	if out.probes, err = m.Int64Counter("weir.probes", metric.WithDescription("Probes of providers turned off and targets cooling down, by provider, kind and result.")); err != nil {
		return nil, err
	}
	return &out, nil
}

func (m *Metrics) probe(ctx context.Context, provider, kind string, ok bool) {
	if m == nil {
		return
	}
	result := "failure"
	if ok {
		result = "success"
	}
	m.probes.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", provider),
		attribute.String("kind", kind), attribute.String("result", result)))
}

func (m *Metrics) request(ctx context.Context, rec *store.Usage, member string) {
	if m == nil {
		return
	}
	target := attribute.NewSet(
		attribute.String("provider", rec.Provider),
		attribute.String("model", rec.UpstreamModel),
	)
	m.requests.Add(ctx, 1, metric.WithAttributes(
		attribute.String("route", rec.Route),
		attribute.String("provider", rec.Provider),
		attribute.String("model", rec.UpstreamModel),
		attribute.String("client_dialect", rec.ClientDialect),
		attribute.String("upstream_dialect", rec.UpstreamDialect),
		attribute.String("status", strconv.Itoa(rec.Status)),
	))
	m.duration.Record(ctx, float64(rec.DurationMillis)/1000, metric.WithAttributeSet(target))
	if rec.TTFTMillis > 0 {
		m.ttft.Record(ctx, float64(rec.TTFTMillis)/1000, metric.WithAttributeSet(target))
	}
	for _, t := range []struct {
		kind string
		n    int64
	}{
		{"input", rec.InputTokens}, {"cache_read", rec.CacheReadTokens},
		{"cache_write", rec.CacheWrite5m + rec.CacheWrite1h}, {"output", rec.OutputTokens},
	} {
		if t.n > 0 {
			m.tokens.Add(ctx, t.n, metric.WithAttributes(
				attribute.String("provider", rec.Provider), attribute.String("model", rec.UpstreamModel),
				attribute.String("member", member), attribute.String("type", t.kind)))
		}
	}
	if rec.Cost > 0 {
		project := ""
		if rec.ProjectID != nil {
			project = rec.ProjectID.String()
		}
		m.cost.Add(ctx, float64(rec.Cost)/1e9, metric.WithAttributes(
			attribute.String("provider", rec.Provider), attribute.String("model", rec.UpstreamModel),
			attribute.String("member", member), attribute.String("project", project)))
	}
}
