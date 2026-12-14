package gateway

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/metric/noop"

	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/store"
)

func TestProbe(t *testing.T) {
	oa := newFake(t, openAIUpstream)
	an := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	})
	p := newProvider("both", "", map[string]string{"openai": oa.srv.URL + "/v1", "anthropic": an.srv.URL})
	e := newEnv(t, []core.Provider{p}, nil)
	res, err := e.gw.Probe(t.Context(), p, "", "up-model", nil)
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
	if ok, _, _ := e.gw.health.available(candidate{up: &Upstream{Provider: p}, target: core.Target{Model: "up-model"}}); !ok {
		t.Error("probe changed health")
	}
	res, err = e.gw.Probe(t.Context(), p, "openai", "up-model", http.DefaultClient)
	if err != nil || len(res) != 1 {
		t.Errorf("one dialect %+v %v", res, err)
	}
	if _, err := e.gw.Probe(t.Context(), p, "gemini", "m", nil); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("missing dialect: %v", err)
	}
	if _, err := e.gw.Probe(t.Context(), core.Provider{Name: "x", Preset: "nope"}, "", "m", nil); err == nil {
		t.Error("bad preset accepted")
	}
	oa.srv.Close()
	res, _ = e.gw.Probe(t.Context(), p, "openai", "m", nil)
	if res[0].OK || res[0].Error == "" {
		t.Errorf("down upstream %+v", res[0])
	}
}

func TestMetrics(t *testing.T) {
	m, err := NewMetrics(noop.NewMeterProvider())
	if err != nil {
		t.Fatal(err)
	}
	m.request(t.Context(), &store.Usage{Status: 200, Route: "r", Provider: "p", InputTokens: 1, Cost: 5, TTFTMillis: 3}, "alice")
	var nilMetrics *Metrics
	nilMetrics.request(t.Context(), &store.Usage{}, "")
}

func TestStatefulNeedsResponses(t *testing.T) {
	oa := newFake(t, openAIUpstream)
	e := newEnv(t, []core.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": oa.srv.URL + "/v1"})},
		[]core.Route{newRoute("m", core.StrategyPriority, target("oa", "up-model", 0, 0))})
	r := e.post("/v1/responses", `{"model":"m","input":"again","previous_response_id":"resp_1"}`)
	if r.status != 400 || !strings.Contains(r.body, "Responses API") {
		t.Errorf("%d %s", r.status, r.body)
	}
}
