package gateway

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

type codexTransport func(*http.Request) (*http.Response, error)

func (f codexTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCodexChatGPTLogin(t *testing.T) {
	const model = "gpt-6-sol"
	const input = `{"model":"gpt-6-sol","stream":true,"store":false,"input":[{"role":"user","content":"ping"}]}`
	providers := []upstream.Provider{{Name: "codex", Preset: upstream.PresetCodex}, {Name: "other", Preset: "openai"}}
	rt := newRoute(model, routing.StrategyPriority,
		routing.Target{Provider: "other", Model: model, Priority: 10}, routing.Target{Provider: "codex", Model: model})
	codexOnly := newRoute("codex-only", routing.StrategyPriority, routing.Target{Provider: "codex", Model: "codex-only"})
	e := newEnv(t, providers, []routing.Route{rt, codexOnly})
	var upstreamCalls atomic.Int32
	client := &http.Client{Transport: codexTransport(func(r *http.Request) (*http.Response, error) {
		upstreamCalls.Add(1)
		if r.URL.Scheme != "https" || r.URL.Host != "chatgpt.com" {
			return nil, fmt.Errorf("unexpected upstream: %s", r.URL.Host)
		}
		auth := r.Header.Get("Authorization")
		if r.Header.Get("ChatGPT-Account-ID") != "signed-in-workspace" || r.Header.Get("X-Weir-Key") != "" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-Host") != "" {
			t.Error("upstream received incorrect authentication headers")
		}
		res := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: r}
		switch {
		case auth == "Bearer expired":
			res.StatusCode = http.StatusUnauthorized
			res.Body = io.NopCloser(strings.NewReader(`{"detail":"private error detail"}`))
		case r.URL.Path == "/backend-api/codex/models":
			if auth != "Bearer caller-token" || r.URL.RawQuery != "client_version=1.2.3" {
				t.Error("incorrect catalog request")
			}
			res.Body = io.NopCloser(strings.NewReader(`{"models":[{"slug":"gpt-6-sol","context_window":123},{"slug":"hidden"}]}`))
		case r.URL.Path == "/backend-api/codex/responses":
			body, _ := io.ReadAll(r.Body)
			if auth != "Bearer caller-token" || !strings.Contains(string(body), `"store":false`) || r.Header.Get("Accept") != "text/event-stream" {
				t.Error("incorrect Responses request")
			}
			res.Header.Set("Content-Type", "text/event-stream")
			res.Header.Set("X-Codex-Turn-State", "turn-token")
			res.Body = io.NopCloser(strings.NewReader("event: response.completed\ndata: " +
				`{"type":"response.completed","response":{"id":"resp_1","model":"gpt-6-sol","status":"completed","output":[],"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}` + "\n\n"))
		default:
			return nil, fmt.Errorf("unexpected path: %s", r.URL.Path)
		}
		return res, nil
	})}
	e.gw.Apply(inference.Build(e.data, testWire, func(string) (*http.Client, error) { return client, nil }))

	headers := map[string]string{"Authorization": "Bearer caller-token", "ChatGPT-Account-ID": "signed-in-workspace",
		"Cookie": "secret=keep-local", "X-Forwarded-Host": "keep-local"}
	if r := e.do(http.MethodPost, codexResponsesPath, input, headers); r.status != 401 {
		t.Fatalf("missing Weir key: %d %s", r.status, r.body)
	}
	if r := e.do(http.MethodPost, codexResponsesPath, input, map[string]string{"X-Weir-Key": e.key}); r.status != 401 {
		t.Fatalf("missing ChatGPT login: %d %s", r.status, r.body)
	}
	if r := e.post("/v1/responses", `{"model":"codex-only","input":"ping"}`); r.status != 400 {
		t.Fatalf("Codex exposed on ordinary Responses endpoint: %d %s", r.status, r.body)
	}
	if n := upstreamCalls.Load(); n != 0 {
		t.Fatalf("upstream called on denied requests: %d", n)
	}
	headers["X-Weir-Key"] = e.key
	if r := e.do(http.MethodGet, codexModelsPath+"?client_version=1.2.3&key=never-forward", "", headers); r.status != 200 ||
		!strings.Contains(r.body, `"context_window":123`) || strings.Contains(r.body, "hidden") || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("catalog: %d %s", r.status, r.body)
	}
	headers["Authorization"] = "Bearer expired"
	if r := e.do(http.MethodPost, codexResponsesPath, input, headers); r.status != 401 || strings.Contains(r.body, "private error detail") {
		t.Fatalf("expired login: %d %s", r.status, r.body)
	}
	headers["Authorization"] = "Bearer caller-token"
	if r := e.do(http.MethodPost, codexResponsesPath, input, headers); r.status != 200 ||
		!strings.Contains(r.body, "response.completed") || r.header.Get("X-Codex-Turn-State") != "turn-token" {
		t.Fatalf("stream: %d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Provider != "codex" || rec.InputTokens != 4 || rec.OutputTokens != 2 {
		t.Errorf("incorrect usage record: %+v", rec)
	}
}
