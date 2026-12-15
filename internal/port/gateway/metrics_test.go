package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/obs/telemetry"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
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
