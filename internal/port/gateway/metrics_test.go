package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/obs/telemetry"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// TestPrometheusNames checks that the units of the instruments leave the
// names deploy/ queries as they were.
func TestPrometheusNames(t *testing.T) {
	prom := telemetry.NewPrometheus()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(prom)))
	if err != nil {
		t.Fatal(err)
	}
	limited := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 429, `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
	})
	good := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("lim", "openai-compatible", map[string]string{"openai": limited.srv.URL + "/v1"}),
		newProvider("ok", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("lim", "up-model", 30, 0), target("ok", "up-model", 10, 0))},
		func(o *Options) { o.Metrics = m })
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m")); r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
	w := httptest.NewRecorder()
	prom.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, name := range []string{
		"weir_requests_total{", "weir_upstream_errors_total{", "weir_request_duration_seconds_bucket{",
		"weir_tokens_total{", "weir_cost_usd_total{", "weir_cooldowns_total{",
		"weir_targets_cooling{", "weir_providers_disabled{", "weir_credentials_disabled{", "weir_target_ttft_seconds{",
	} {
		if !strings.Contains(w.Body.String(), name) {
			t.Errorf("no %s in\n%s", name, w.Body.String())
		}
	}
}

func TestRequestRouteLabels(t *testing.T) {
	prom := telemetry.NewPrometheus()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(prom)))
	if err != nil {
		t.Fatal(err)
	}
	good := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("ok", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"})}, []routing.Route{newRoute("known", routing.StrategyPriority, target("ok", "up-model", 1, 0))}, func(o *Options) { o.Metrics = m })
	for _, path := range []string{"/v1/chat/completions", "/v1/embeddings", "/v1beta/models/random:generateContent"} {
		r := e.post(path, `{"model":"random","input":"hello"}`)
		if r.status != 404 || e.rec.last(t).Route != "random" {
			t.Fatalf("%s: %d", path, r.status)
		}
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "KNOWN")); r.status != 200 {
		t.Fatal(r.status)
	}
	w := httptest.NewRecorder()
	prom.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	got := w.Body.String()
	if strings.Contains(got, "random") || strings.Contains(got, `route="KNOWN"`) || !strings.Contains(got, `route="known"`) || !strings.Contains(got, `route="unknown"`) {
		t.Error("route label was not normalized")
	}
}

// TestQuotaMetrics checks the quota gauges: the windows and balance of
// a credential a reader read, and an admin's balance weir estimates.
func TestQuotaMetrics(t *testing.T) {
	prom := telemetry.NewPrometheus()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(prom)))
	if err != nil {
		t.Fatal(err)
	}
	read := newProvider("ds", "deepseek", map[string]string{"openai": "http://127.0.0.1:1/v1"})
	read.Credential = ""
	read.Credentials = []upstream.Credential{{ID: uuid.NewV7(), ProviderID: read.ID, Label: "plan", Secret: "sk-1"}}
	manual := newProvider("oa", "openai", map[string]string{"openai": "http://127.0.0.1:1/v1"})
	manual.Credential = ""
	manual.Credentials = []upstream.Credential{{ID: uuid.NewV7(), ProviderID: manual.ID, Label: "team", Secret: "sk-2",
		Balance: &upstream.Balance{Amount: "50", Currency: "USD", Low: "100"}}}
	e := newEnv(t, []upstream.Provider{read, manual}, nil, func(o *Options) { o.Metrics = m })
	now := time.Now()
	resets := now.Add(time.Hour)
	e.gw.Router().ApplyQuotas(
		upstream.Quota{ProviderID: read.ID, CredentialID: read.Credentials[0].ID, ReadAt: &now, Plan: "pro",
			Windows: []upstream.QuotaWindow{{Name: "5h", Used: 100, Limit: 100, ResetsAt: &resets}}, Error: ""},
		upstream.Quota{ProviderID: manual.ID, CredentialID: manual.Credentials[0].ID, ReadAt: &now,
			Balance: new(42.5), Currency: "USD", Estimated: true, LowBalance: new(100.0)},
	)
	w := httptest.NewRecorder()
	prom.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	got := w.Body.String()
	for _, want := range []string{
		`weir_quota_window_used_ratio{credential="plan",`,
		`weir_quota_window_resets_in_seconds{credential="plan",`,
		`weir_quota_exhausted{credential="plan",`,
		`weir_quota_balance{credential="team",currency="USD",estimated="true",`,
		`weir_quota_balance_low{credential="team",`,
		`weir_quota_read_failing{credential="team",`,
		`weir_quota_read_age_seconds{credential="team",`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	for line := range strings.SplitSeq(got, "\n") {
		switch {
		case strings.HasPrefix(line, `weir_quota_exhausted{credential="plan"`) && !strings.HasSuffix(line, " 1"),
			strings.HasPrefix(line, `weir_quota_balance_low{credential="team"`) && !strings.HasSuffix(line, " 1"),
			strings.HasPrefix(line, `weir_quota_window_used_ratio{credential="plan"`) && (!strings.HasSuffix(line, " 1") || !strings.Contains(line, `plan="pro"`)):
			t.Errorf("unexpected %s", line)
		}
	}
}
