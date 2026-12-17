package gateway

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestClaudeOAuth(t *testing.T) {
	const model = "claude-sonnet-4-5"
	const input = `{"model":"claude-sonnet-4-5","max_tokens":32,"messages":[{"role":"user","content":"ping"}]}`
	id := uuid.NewV4()
	grant := upstream.OAuthGrant{Preset: upstream.PresetClaude, Owner: uuid.NewV4(), Subject: "ocon_test", ClientID: "clid_test", Access: "stale", Refresh: "secret"}
	secret, _ := json.Marshal(grant)
	p := upstream.Provider{Name: "linked", Preset: upstream.PresetClaude, Credentials: []upstream.Credential{{ID: id, Label: "one", Secret: string(secret)}}}
	rt := newRoute(model, routing.StrategyPriority, routing.Target{Provider: "linked", Model: model})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt}, func(o *Options) {
		o.ClaudeToken = func(_ context.Context, cred, owner uuid.UUID) (string, error) {
			if cred != id || owner != grant.Owner {
				t.Error("wrong token lookup")
			}
			return "current", nil
		}
	})
	transport := &http.Client{Transport: codexTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != claudeBase+"/v1/messages" || req.Header.Get("Authorization") != "Bearer current" || req.Header.Get("X-Api-Key") != "" || req.Header.Get("Anthropic-Version") == "" {
			t.Error("invalid Claude request")
		}
		body := `{"type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"pong"}],"usage":{"input_tokens":3,"output_tokens":1},"stop_reason":"end_turn"}`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
	apply := func() {
		e.gw.Apply(inference.Build(e.data, testWire, func(string) (*http.Client, error) { return transport, nil }))
	}
	apply()
	if r := e.post(claudeMessagesPath, input); r.status != 400 {
		t.Fatal("foreign grant accepted", r.status)
	}
	grant.Owner = e.member.ID
	secret, _ = json.Marshal(grant)
	e.data.Providers[0].Credentials[0].Secret = string(secret)
	apply()
	if r := e.post("/v1/messages", input); r.status != 400 {
		t.Fatal("unexpected shared billing", r.status)
	}
	if r := e.post(claudeMessagesPath, input); r.status != 200 || !strings.Contains(r.body, "pong") {
		t.Fatal(r.status, r.body)
	}
	if r := e.do("GET", claudeModelsPath, "", map[string]string{"Authorization": "Bearer " + e.key}); !strings.Contains(r.body, model) {
		t.Fatal("missing model", r.body)
	}
}
