package gateway

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/mcp"
	"github.com/luminyra/weir/internal/domain/safety"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// Metrics records weir's request metrics with OpenTelemetry.
type Metrics struct {
	counts   metric.Int64Counter
	requests metric.Int64Counter
	tokens   metric.Int64Counter
	cost     metric.Float64Counter
	duration metric.Float64Histogram
	ttft     metric.Float64Histogram
	probes   metric.Int64Counter
	cools    metric.Int64Counter
	upErrors metric.Int64Counter
	findings metric.Int64Counter
	mcpCalls metric.Int64Counter
	mcpTime  metric.Float64Histogram
	disables metric.Int64Counter
	credOffs metric.Int64Counter
	unread   metric.Int64Counter
	meter    metric.Meter
	// unavailable and disabled are gauges a gateway observes.
	unavailable metric.Int64ObservableGauge
	disabled    metric.Int64ObservableGauge
	credsOff    metric.Int64ObservableGauge
	speedTTFT   metric.Float64ObservableGauge
	speedTPS    metric.Float64ObservableGauge
	quotaUsed   metric.Float64ObservableGauge
	quotaReset  metric.Float64ObservableGauge
	balance     metric.Float64ObservableGauge
	balanceLow  metric.Int64ObservableGauge
	quotaSpent  metric.Int64ObservableGauge
	quotaFailed metric.Int64ObservableGauge
	quotaAge    metric.Float64ObservableGauge
}

var latencyBuckets = []float64{0.1, 0.25, 0.5, 1, 2, 4, 8, 15, 30, 60, 120, 300, 600}

// NewMetrics creates the instruments.
func NewMetrics(mp metric.MeterProvider) (*Metrics, error) {
	m := mp.Meter(Instrumentation)
	var out Metrics
	var err error
	out.meter = m
	if out.counts, err = m.Int64Counter("weir.token_counts", metric.WithUnit("{request}")); err != nil {
		return nil, err
	}
	if out.requests, err = m.Int64Counter("weir.requests", metric.WithUnit("{request}"), metric.WithDescription("Model requests by route, provider, model, member, dialects, status and error kind.")); err != nil {
		return nil, err
	}
	if out.tokens, err = m.Int64Counter("weir.tokens", metric.WithUnit("{token}"), metric.WithDescription("Tokens by provider, model, member and type.")); err != nil {
		return nil, err
	}
	if out.cost, err = m.Float64Counter("weir.cost", metric.WithUnit("usd"), metric.WithDescription("Cost of requests at provider prices, by provider, model, member and project.")); err != nil {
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
	if out.upErrors, err = m.Int64Counter("weir.upstream.errors", metric.WithUnit("{error}"), metric.WithDescription("Failed upstream attempts, failed over or not, by provider, model, credential, status and kind.")); err != nil {
		return nil, err
	}
	if out.findings, err = m.Int64Counter("weir.safety.findings", metric.WithUnit("{match}"), metric.WithDescription("Matches of content policies by policy, rule, stage and action.")); err != nil {
		return nil, err
	}
	if out.mcpCalls, err = m.Int64Counter("weir.mcp.calls", metric.WithUnit("{call}"), metric.WithDescription("Calls of MCP tools by server, tool and outcome.")); err != nil {
		return nil, err
	}
	if out.mcpTime, err = m.Float64Histogram("weir.mcp.call.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(latencyBuckets...),
		metric.WithDescription("Time a call of an MCP tool took, by server and outcome.")); err != nil {
		return nil, err
	}
	if out.cools, err = m.Int64Counter("weir.cooldowns", metric.WithUnit("{cooldown}"), metric.WithDescription("Targets or credentials sent to cool down, by provider, model, credential and reason.")); err != nil {
		return nil, err
	}
	if out.disables, err = m.Int64Counter("weir.provider.disables", metric.WithUnit("{disable}"), metric.WithDescription("Providers without credentials that weir turned off when the upstream refused them, by provider.")); err != nil {
		return nil, err
	}
	if out.credOffs, err = m.Int64Counter("weir.credential.disables", metric.WithUnit("{disable}"), metric.WithDescription("Credentials weir turned off when the upstream refused them, by provider and credential.")); err != nil {
		return nil, err
	}
	if out.unread, err = m.Int64Counter("weir.linger.refused", metric.WithUnit("{answer}"), metric.WithDescription("Answers of charging applications not read on after their client left, by application and the limit reached: user, application or credential.")); err != nil {
		return nil, err
	}
	if out.credsOff, err = m.Int64ObservableGauge("weir.credentials.disabled", metric.WithUnit("{credential}"), metric.WithDescription("Credentials turned off now, by provider, credential and by whom.")); err != nil {
		return nil, err
	}
	if out.unavailable, err = m.Int64ObservableGauge("weir.targets.cooling", metric.WithUnit("{target}"), metric.WithDescription("Targets cooling down now, by provider and reason: rate_limit, out_of_credit, or other for an overload or a 403.")); err != nil {
		return nil, err
	}
	if out.disabled, err = m.Int64ObservableGauge("weir.providers.disabled", metric.WithUnit("{provider}"), metric.WithDescription("Providers turned off now, by provider and by whom.")); err != nil {
		return nil, err
	}
	if out.speedTTFT, err = m.Float64ObservableGauge("weir.target.ttft", metric.WithUnit("s"),
		metric.WithDescription("This instance's moving average of a target's time to the first token, which the fastest strategy ranks by.")); err != nil {
		return nil, err
	}
	if out.speedTPS, err = m.Float64ObservableGauge("weir.target.output_tokens_per_second", metric.WithUnit("{token}/s"),
		metric.WithDescription("This instance's moving average of a target's output speed in streamed replies.")); err != nil {
		return nil, err
	}
	if out.quotaUsed, err = m.Float64ObservableGauge("weir.quota.window.used_ratio", metric.WithUnit("1"),
		metric.WithDescription("Share of a credential's allowance window used, 0 to 1, as its quota reader last read it, by provider, credential, window and plan.")); err != nil {
		return nil, err
	}
	if out.quotaReset, err = m.Float64ObservableGauge("weir.quota.window.resets_in", metric.WithUnit("s"),
		metric.WithDescription("Seconds until a credential's allowance window renews, by provider, credential and window.")); err != nil {
		return nil, err
	}
	if out.balance, err = m.Float64ObservableGauge("weir.quota.balance", metric.WithUnit("{currency}"),
		metric.WithDescription("A credential's balance as its quota reader last read it, or as weir estimates it from an admin's balance, by provider, credential, currency and estimated.")); err != nil {
		return nil, err
	}
	if out.balanceLow, err = m.Int64ObservableGauge("weir.quota.balance.low", metric.WithUnit("{credential}"),
		metric.WithDescription("1 while a credential's balance is under its low mark, else 0, by provider and credential.")); err != nil {
		return nil, err
	}
	if out.quotaSpent, err = m.Int64ObservableGauge("weir.quota.exhausted", metric.WithUnit("{credential}"),
		metric.WithDescription("1 while a credential rests because its quota is spent, else 0, by provider and credential.")); err != nil {
		return nil, err
	}
	if out.quotaFailed, err = m.Int64ObservableGauge("weir.quota.read.failing", metric.WithUnit("{credential}"),
		metric.WithDescription("1 while a credential's last quota read failed, else 0, by provider, credential and source.")); err != nil {
		return nil, err
	}
	if out.quotaAge, err = m.Float64ObservableGauge("weir.quota.read.age", metric.WithUnit("s"),
		metric.WithDescription("Seconds since a credential's quota was last read successfully, by provider, credential and source.")); err != nil {
		return nil, err
	}
	if out.probes, err = m.Int64Counter("weir.probes", metric.WithUnit("{probe}"), metric.WithDescription("Probes of providers and credentials turned off and targets cooling down, by provider, kind and result.")); err != nil {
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

func (m *Metrics) request(ctx context.Context, rec *usage.Record, member string) {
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
		attribute.String("member", member),
		attribute.String("client_dialect", rec.ClientDialect),
		attribute.String("upstream_dialect", rec.UpstreamDialect),
		attribute.String("status", strconv.Itoa(rec.Status)),
		attribute.String("error", rec.ErrorKind),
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
		{"audio_input", rec.AudioInputTokens}, {"audio_output", rec.AudioOutputTokens},
		{"image_input", rec.ImageInputTokens}, {"image_output", rec.ImageOutputTokens},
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

func (m *Metrics) cooldown(ctx context.Context, c inference.Candidate, reason string) {
	if m == nil {
		return
	}
	credential := c.Label()
	if reason == "overload" {
		credential = "" // the whole target cools down
	}
	m.cools.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", c.Up.Name),
		attribute.String("model", c.Target.Model), attribute.String("credential", credential), attribute.String("reason", reason)))
}

func (m *Metrics) safety(ctx context.Context, f safety.Finding) {
	if m == nil {
		return
	}
	m.findings.Add(ctx, int64(f.Count), metric.WithAttributes(attribute.String("policy", f.Policy), attribute.String("rule", f.Rule),
		attribute.String("stage", f.Stage), attribute.String("action", string(f.Action))))
}

// notReadOn records an answer whose cost is estimated because a limit of
// those read on is reached.
func (m *Metrics) notReadOn(ctx context.Context, application, limit string) {
	if m == nil {
		return
	}
	m.unread.Add(ctx, 1, metric.WithAttributes(attribute.String("application", application), attribute.String("limit", limit)))
}

// mcpCall records a call of an MCP tool. Names no server has are not
// recorded: a client chooses them.
func (m *Metrics) mcpCall(ctx context.Context, c mcp.Call) {
	if m == nil {
		return
	}
	server, tool := c.Server, c.Tool
	if c.Outcome == mcp.OutcomeUnknownTool {
		server, tool = cmp.Or(server, "unknown"), "unknown"
	}
	m.mcpCalls.Add(ctx, 1, metric.WithAttributes(attribute.String("server", server), attribute.String("tool", tool), attribute.String("outcome", c.Outcome)))
	m.mcpTime.Record(ctx, float64(c.DurationMillis)/1000, metric.WithAttributes(attribute.String("server", server), attribute.String("outcome", c.Outcome)))
}

func (m *Metrics) upstreamError(ctx context.Context, c inference.Candidate, status int, kind string) {
	if m == nil {
		return
	}
	m.upErrors.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", c.Up.Name), attribute.String("model", c.Target.Model),
		attribute.String("credential", c.Label()), attribute.String("status", strconv.Itoa(status)), attribute.String("kind", kind)))
}

func (m *Metrics) disable(ctx context.Context, provider string) {
	if m == nil {
		return
	}
	m.disables.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", provider)))
}

func (m *Metrics) disableCredential(ctx context.Context, provider, credential string) {
	if m == nil {
		return
	}
	m.credOffs.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", provider), attribute.String("credential", credential)))
}

// observe reports the gauges of g at each collection.
func (m *Metrics) observe(g *Gateway) error {
	if m == nil {
		return nil
	}
	_, err := m.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		counts := map[[2]string]int64{}
		for id, c := range g.health.CoolingAll() {
			name, _, _ := strings.Cut(id, "|")
			reason := "other"
			switch {
			case c.Unpaid:
				reason = inference.OutOfCredit
			case c.RateLimit:
				reason = "rate_limit"
			}
			counts[[2]string{name, reason}]++
		}
		for k, n := range counts {
			o.ObserveInt64(m.unavailable, n, metric.WithAttributes(attribute.String("provider", k[0]), attribute.String("reason", k[1])))
		}
		st := g.State()
		for _, up := range st.SortedUpstreams() {
			by := ""
			switch {
			case up.Disabled:
				by = cmp.Or(up.DisabledBy, upstream.DisabledAdmin)
			case g.health.IsOff(up.Name):
				by = upstream.DisabledAuto
			default:
				o.ObserveInt64(m.disabled, 0, metric.WithAttributes(attribute.String("provider", up.Name), attribute.String("by", "")))
				continue
			}
			o.ObserveInt64(m.disabled, 1, metric.WithAttributes(attribute.String("provider", up.Name), attribute.String("by", by)))
		}
		for _, up := range st.SortedUpstreams() {
			for _, c := range up.Pool {
				by, n := "", int64(1)
				switch {
				case c.Disabled:
					by = cmp.Or(c.DisabledBy, upstream.DisabledAdmin)
				case g.health.IsCredOff(c.ID):
					by = upstream.DisabledAuto
				default:
					n = 0
				}
				o.ObserveInt64(m.credsOff, n, metric.WithAttributes(attribute.String("provider", up.Name),
					attribute.String("credential", c.Label), attribute.String("by", by)))
			}
		}
		for id, sp := range g.health.Speeds() {
			name, model, _, one := inference.SplitID(id)
			if one {
				continue // a credential's; the gauges are by target
			}
			attrs := metric.WithAttributes(attribute.String("provider", name), attribute.String("model", model))
			o.ObserveFloat64(m.speedTTFT, sp.TTFT, attrs)
			if sp.TPS > 0 {
				o.ObserveFloat64(m.speedTPS, sp.TPS, attrs)
			}
		}
		m.observeQuotas(o, g.router.Quotas(""), time.Now())
		return nil
	}, m.unavailable, m.disabled, m.credsOff, m.speedTTFT, m.speedTPS,
		m.quotaUsed, m.quotaReset, m.balance, m.balanceLow, m.quotaSpent, m.quotaFailed, m.quotaAge)
	return err
}

// observeQuotas reports the quota gauges of each credential with a quota
// source or an admin's balance.
func (m *Metrics) observeQuotas(o metric.Observer, qs []inference.QuotaStatus, now time.Time) {
	for _, s := range qs {
		who := []attribute.KeyValue{attribute.String("provider", s.Provider), attribute.String("credential", s.Credential)}
		src := metric.WithAttributes(append(who, attribute.String("source", s.Source))...)
		failing := int64(0)
		if s.Error != "" {
			failing = 1
		}
		o.ObserveInt64(m.quotaFailed, failing, src)
		if s.ReadAt != nil {
			o.ObserveFloat64(m.quotaAge, max(now.Sub(*s.ReadAt).Seconds(), 0), src)
		}
		if s.ReadAt == nil {
			continue // never read: nothing to tell yet
		}
		spent := int64(0)
		if s.Exhausted {
			spent = 1
		}
		o.ObserveInt64(m.quotaSpent, spent, metric.WithAttributes(who...))
		for _, w := range s.Windows {
			if w.Limit <= 0 {
				continue
			}
			attrs := append(slices.Clone(who), attribute.String("window", w.Name))
			o.ObserveFloat64(m.quotaUsed, w.Share(), metric.WithAttributes(append(attrs, attribute.String("plan", s.Plan))...))
			if w.ResetsAt != nil {
				o.ObserveFloat64(m.quotaReset, max(w.ResetsAt.Sub(now).Seconds(), 0), metric.WithAttributes(attrs...))
			}
		}
		if s.Balance != nil {
			o.ObserveFloat64(m.balance, *s.Balance, metric.WithAttributes(append(slices.Clone(who),
				attribute.String("currency", s.Currency), attribute.Bool("estimated", s.Estimated))...))
			low := int64(0)
			if s.LowBalance != nil && *s.Balance < *s.LowBalance {
				low = 1
			}
			o.ObserveInt64(m.balanceLow, low, metric.WithAttributes(who...))
		}
	}
}
