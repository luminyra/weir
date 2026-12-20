package gateway

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestBrowserLinkedChatGPTRoute(t *testing.T) {
	const model = "gpt-6-sol"
	const input = `{"model":"gpt-6-sol","stream":true,"store":true,"input":"ping"}`
	credID := uuid.NewV4()
	linked, err := json.Marshal(upstream.OAuthGrant{Owner: uuid.NewV4(), Subject: "account", ClientID: "oaiapp_test",
		Access: "stored-access", Refresh: "refresh", Expires: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	providers := []upstream.Provider{{Name: "linked", Preset: upstream.PresetChatGPT, Credentials: []upstream.Credential{{ID: credID, Label: "account", Secret: string(linked)}}}}
	rt := newRoute(model, routing.StrategyPriority, routing.Target{Provider: "linked", Model: model})
	e := newEnv(t, providers, []routing.Route{rt}, func(o *Options) {
		o.ChatGPTToken = func(_ context.Context, id, owner uuid.UUID) (string, error) {
			if id != credID || owner == (uuid.UUID{}) {
				t.Error("token lookup did not receive the credential and member ID")
			}
			return "fresh-access", nil
		}
	})
	transport := &http.Client{Transport: codexTransport(func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		if req.URL.String() != "https://api.openai.com/v1/responses" ||
			req.Header.Get("Authorization") != "Bearer fresh-access" || strings.Contains(string(body), `"store":true`) ||
			!strings.Contains(string(body), `"store":false`) {
			t.Error("unexpected ChatGPT Plan upstream request")
		}
		events := "event: response.completed\ndata: " +
			`{"type":"response.completed","response":{"id":"resp_1","model":"gpt-6-sol","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}}` + "\n\n"
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"},
			"X-Codex-Primary-Used-Percent": {"30"}, "X-Codex-Primary-Window-Minutes": {"300"}}, Body: io.NopCloser(strings.NewReader(events)), Request: req}, nil
	})}
	apply := func() {
		e.gw.Apply(inference.Build(e.data, testWire, func(string) (*http.Client, error) { return transport, nil }))
	}
	apply()
	if r := e.post(chatGPTResponsesPath, input); r.status != 400 {
		t.Fatalf("other member's grant accepted: %d", r.status)
	}
	if r := e.do(http.MethodGet, chatGPTModelsPath, "", map[string]string{"Authorization": "Bearer " + e.key}); strings.Contains(r.body, model) {
		t.Fatal("catalog showed another member's grant")
	}
	grant, _ := upstream.ParseOAuthGrant(string(linked))
	grant.Owner = e.member.ID
	linked, _ = json.Marshal(grant)
	e.data.Providers[0].Credentials[0].Secret = string(linked)
	apply()
	if r := e.post("/v1/responses", input); r.status != 400 {
		t.Fatalf("regular endpoint offered a ChatGPT billing path: %d", r.status)
	}
	if r := e.post(chatGPTResponsesPath, input); r.status != 200 || !strings.Contains(r.body, "response.completed") {
		t.Fatalf("linked member request: %d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Provider != "linked" || rec.InputTokens != 3 {
		t.Errorf("incorrect usage: %+v", rec)
	}
	e.data.Providers[0].Credentials = append(e.data.Providers[0].Credentials,
		upstream.Credential{ID: uuid.NewV4(), Label: "second", Secret: string(linked)})
	apply()
	if r := e.post(chatGPTResponsesPath, input); r.status != 400 || !strings.Contains(r.body, "X-Weir-Account") {
		t.Fatalf("multiple accounts must be selected explicitly: %d %s", r.status, r.body)
	}
	headers := map[string]string{"Authorization": "Bearer " + e.key, "X-Weir-Account": "linked:account"}
	if r := e.do(http.MethodPost, chatGPTResponsesPath, input, headers); r.status != 200 {
		t.Fatalf("explicit linked account: %d %s", r.status, r.body)
	}
	// Limit headers on the answers, if OpenAI sends them, are the linked
	// credential's quota.
	qs := e.gw.Quotas("linked")
	if len(qs) != 1 || qs[0].Credential != "account" || qs[0].Source != inference.QuotaHeaders || len(qs[0].Windows) != 1 || qs[0].Windows[0].Used != 30 {
		t.Errorf("quotas %+v", qs)
	}
}
