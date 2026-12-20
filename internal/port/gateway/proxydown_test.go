package gateway

import (
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A target whose pool proxy is down is skipped as proxy_down without a
// call, and the next target serves; once the proxy is back, the next
// snapshot sends to it again.
func TestProxyDownSkipsTarget(t *testing.T) {
	behind, next := newFake(t, openAIUpstream), newFake(t, openAIUpstream)
	proxy := uuid.NewV7()
	a := newProvider("a", "openai-compatible", map[string]string{"openai": behind.srv.URL + "/v1"})
	a.ProxyID, a.ProxyAddress, a.ProxyDown = &proxy, "http://127.0.0.1:1", true
	b := newProvider("b", "openai-compatible", map[string]string{"openai": next.srv.URL + "/v1"})
	rt := newRoute("chat", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 0, 0))
	e := newEnv(t, []upstream.Provider{a, b}, []routing.Route{rt})

	r := e.post("/v1/chat/completions", chatHi)
	rec := e.rec.last(t)
	if r.status != 200 || rec.Provider != "b" || behind.calls.Load() != 0 || next.calls.Load() != 1 {
		t.Fatalf("status %d provider %q, calls behind %d next %d: %s", r.status, rec.Provider, behind.calls.Load(), next.calls.Load(), r.body)
	}
	skipped := false
	for _, ev := range rec.RoutingEvents {
		skipped = skipped || ev.Action == "skip" && ev.Reason == "proxy_down" && ev.Provider == "a"
	}
	if !skipped {
		t.Errorf("routing events %+v", rec.RoutingEvents)
	}

	// The proxy came back: the reload brings a in at once.
	e.data.Providers[0].ProxyDown = false
	e.data.Providers[0].ProxyAddress = ""
	e.apply()
	if r := e.post("/v1/chat/completions", chatHi); r.status != 200 || e.rec.last(t).Provider != "a" || behind.calls.Load() != 1 {
		t.Fatalf("after recovery %d %q: %s", r.status, e.rec.last(t).Provider, r.body)
	}
}
