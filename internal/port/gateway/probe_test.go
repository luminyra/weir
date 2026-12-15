package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"

	"github.com/luminyra/weir/internal/application/inference"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestProbe(t *testing.T) {
	oa := newFake(t, openAIUpstream)
	an := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	})
	p := newProvider("both", "", map[string]string{"openai": oa.srv.URL + "/v1", "anthropic": an.srv.URL})
	e := newEnv(t, []upstream.Provider{p}, nil)
	res, err := e.gw.Probe(t.Context(), p, "", "", "up-model", nil)
	if err != nil || len(res) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if res[0].Dialect != "anthropic" || res[0].OK || res[0].Status != 401 || !strings.Contains(res[0].Error, "invalid x-api-key") {
		t.Errorf("anthropic %+v", res[0])
	}
	if res[1].Dialect != "openai" || !res[1].OK || !strings.Contains(res[1].Output, "hello from openai") {
		t.Errorf("openai %+v", res[1])
	}
	// The probe changes no health: the provider is not disabled.
	if ok, _, _ := e.gw.health.Available(inference.Candidate{Up: &inference.Upstream{Provider: p}, Target: routing.Target{Model: "up-model"}}); !ok {
		t.Error("probe changed health")
	}
	res, err = e.gw.Probe(t.Context(), p, "", "openai", "up-model", http.DefaultClient)
	if err != nil || len(res) != 1 {
		t.Errorf("one dialect %+v %v", res, err)
	}
	if _, err := e.gw.Probe(t.Context(), p, "", "gemini", "m", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("missing dialect: %v", err)
	}
	if _, err := e.gw.Probe(t.Context(), upstream.Provider{Name: "x", Preset: "nope"}, "", "", "m", nil); err == nil {
		t.Error("bad preset accepted")
	}
	oa.srv.Close()
	res, _ = e.gw.Probe(t.Context(), p, "", "openai", "m", nil)
	if res[0].OK || res[0].Error == "" {
		t.Errorf("down upstream %+v", res[0])
	}
}

func TestMetrics(t *testing.T) {
	m, err := NewMetrics(noop.NewMeterProvider())
	if err != nil {
		t.Fatal(err)
	}
	m.request(t.Context(), &usage.Record{Status: 200, Route: "r", Provider: "p", InputTokens: 1, Cost: 5, TTFTMillis: 3}, "alice")
	var nilMetrics *Metrics
	nilMetrics.request(t.Context(), &usage.Record{}, "")
}

func TestStatefulNeedsResponses(t *testing.T) {
	oa := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": oa.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("oa", "up-model", 0, 0))})
	r := e.post("/v1/responses", `{"model":"m","input":"again","previous_response_id":"resp_1"}`)
	if r.status != 400 || !strings.Contains(r.body, "Responses API") {
		t.Errorf("%d %s", r.status, r.body)
	}
}

func TestMetricsRecorded(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	if err != nil {
		t.Fatal(err)
	}
	limited := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 429, `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
	})
	refused := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 401, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
	})
	good := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("lim", "openai-compatible", map[string]string{"openai": limited.srv.URL + "/v1"}),
		newProvider("ref", "openai-compatible", map[string]string{"openai": refused.srv.URL + "/v1"}),
		newProvider("ok", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("lim", "up-model", 30, 0), target("ref", "up-model", 20, 0), target("ok", "up-model", 10, 0))},
		func(o *Options) { o.Metrics = m })
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
	<-e.dis.ch
	e.gw.NewProber(ProberOptions{}).Round(t.Context())

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			var attrs []string
			switch d := md.Data.(type) {
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					attrs = append(attrs, p.Attributes.Encoded(attribute.DefaultEncoder()))
				}
			case metricdata.Gauge[int64]:
				for _, p := range d.DataPoints {
					attrs = append(attrs, fmt.Sprintf("%s=%d", p.Attributes.Encoded(attribute.DefaultEncoder()), p.Value))
				}
			case metricdata.Sum[float64]:
				for _, p := range d.DataPoints {
					attrs = append(attrs, p.Attributes.Encoded(attribute.DefaultEncoder()))
				}
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					attrs = append(attrs, p.Attributes.Encoded(attribute.DefaultEncoder()))
				}
			}
			slices.Sort(attrs)
			seen[md.Name] = strings.Join(attrs, " ")
		}
	}
	for name, want := range map[string]string{
		"weir.requests":             "member=alice",
		"weir.cooldowns":            "reason=rate_limit",
		"weir.upstream.errors":      "credential=default,kind=authentication,model=up-model,provider=ref,status=401",
		"weir.credential.disables":  "credential=default,provider=ref",
		"weir.targets.cooling":      "provider=lim,reason=rate_limit=1",
		"weir.providers.disabled":   "by=,provider=ref=0",
		"weir.credentials.disabled": "by=auto,credential=default,provider=ref=1",
		"weir.tokens":               "type=input",
		"weir.cost":                 "project=",
		"weir.request.duration":     "provider=ok",
	} {
		if !strings.Contains(seen[name], want) {
			t.Errorf("%s: %q lacks %q", name, seen[name], want)
		}
	}
	if !strings.Contains(seen["weir.providers.disabled"], "by=,provider=ok=0") {
		t.Errorf("working provider: %q", seen["weir.providers.disabled"])
	}
}
