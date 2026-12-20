package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A token the upstream refuses is not reused once the credential is back.
func TestGrokForgetsRefusedToken(t *testing.T) {
	const model = "grok-4"
	id := uuid.NewV7()
	p := upstream.Provider{ID: uuid.NewV7(), Name: "grok", Preset: upstream.PresetGrok, Credentials: []upstream.Credential{{ID: id, Label: "sub", Secret: "{}"}}}
	rt := newRoute(model, routing.StrategyPriority, routing.Target{Provider: "grok", Model: model})
	var current atomic.Value
	current.Store("revoked")
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt}, func(o *Options) {
		o.SharedToken = func(context.Context, uuid.UUID, *http.Client) (upstream.OAuthGrant, error) {
			return upstream.OAuthGrant{Access: current.Load().(string), Expires: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}, nil
		}
	})
	transport := &http.Client{Transport: codexTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer fresh" {
			return &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"error":"unauthorized"}`)), Request: req}, nil
		}
		body := `{"id":"c","object":"chat.completion","model":"grok-4","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
	e.gw.Apply(inference.Build(e.data, testWire, func(string) (*http.Client, error) { return transport, nil }))
	input := `{"model":"grok-4","messages":[{"role":"user","content":"ping"}]}`
	if r := e.post("/v1/chat/completions", input); r.status == 200 {
		t.Fatal("a revoked token was accepted")
	}
	// The account is linked again and the credential turned back on.
	current.Store("fresh")
	e.gw.health.EnableCred(id)
	if r := e.post("/v1/chat/completions", input); r.status != 200 || !strings.Contains(r.body, "pong") {
		t.Fatalf("after relinking: %d %s", r.status, r.body)
	}
}

func TestSharedTokensBound(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	var c sharedTokens
	live := uuid.NewV7()
	c.put(live, "live", now.Add(time.Hour), now)
	for range maxSharedTokens - 1 {
		c.put(uuid.NewV7(), "stale", now.Add(time.Minute), now)
	}
	c.put(uuid.NewV7(), "new", now.Add(time.Hour), now)
	if tok, ok := c.get(live, now); !ok || tok != "live" || len(c.tokens) != 2 {
		t.Errorf("a full cache dropped a live token or kept stale ones: %v %d", ok, len(c.tokens))
	}
	c.forget(live)
	if _, ok := c.get(live, now); ok {
		t.Error("forgotten token returned")
	}
}
