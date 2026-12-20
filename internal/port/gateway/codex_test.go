package gateway

import (
	"context"
	"fmt"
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

type codexTransport func(*http.Request) (*http.Response, error)

func (f codexTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCodexChatGPTLogin(t *testing.T) {
	const model = "gpt-6-sol"
	const input = `{"model":"gpt-6-sol","stream":true,"store":false,"input":[{"role":"user","content":"ping"}]}`
	providers := []upstream.Provider{{Name: "codex", Preset: upstream.PresetCodex}, {Name: "other", Preset: "openai"}}
	rt := newRoute(model, routing.StrategyPriority,
		routing.Target{Provider: "other", Model: model, Priority: 10}, routing.Target{Provider: "codex", Model: model})
	codexOnly := newRoute("codex-only", routing.StrategyPriority, routing.Target{Provider: "codex", Model: "codex-only"})
	alerts := make(chan upstream.Quota, 4)
	e := newEnv(t, providers, []routing.Route{rt, codexOnly}, func(o *Options) {
		o.QuotaRead = func(_ context.Context, src upstream.QuotaSource, _, cur upstream.Quota) {
			if src.Kind == inference.QuotaHeaders {
				alerts <- cur
			}
		}
	})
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
			res.Header.Set("X-Codex-Primary-Used-Percent", "42.5")
			res.Header.Set("X-Codex-Primary-Window-Minutes", "300")
			res.Header.Set("X-Codex-Primary-Reset-At", "1798452000")
			res.Header.Set("X-Codex-Secondary-Used-Percent", "91")
			res.Header.Set("X-Codex-Secondary-Window-Minutes", "10080")
			res.Header.Set("X-Codex-Credits-Balance", "12")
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

	// The plan's limits reach the client, and weir keeps them for the
	// member's ChatGPT account.
	if r := e.do(http.MethodPost, codexResponsesPath, input, headers); r.header.Get("X-Codex-Primary-Used-Percent") != "42.5" {
		t.Errorf("limit headers not passed on: %v", r.header)
	}
	qs := e.gw.Quotas("codex")
	if len(qs) != 1 || qs[0].Source != inference.QuotaHeaders || qs[0].Credential != "alice/signed-i" || len(qs[0].Windows) != 2 ||
		qs[0].Windows[0].Name != "5h" || qs[0].Windows[0].Used != 42.5 || qs[0].Windows[0].ResetsAt == nil ||
		qs[0].Windows[1].Name != "week" || qs[0].Balance == nil || *qs[0].Balance != 12 {
		t.Fatalf("observed quotas %+v", qs)
	}
	select {
	case q := <-alerts:
		if len(q.Windows) != 2 || q.Windows[1].Used != 91 {
			t.Errorf("alerted with %+v", q)
		}
	case <-time.After(5 * time.Second):
		t.Error("no alert check of the observed quota")
	}
	select {
	case q := <-alerts:
		t.Errorf("a second check within the minute: %+v", q)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestCodexLimitHeaders(t *testing.T) {
	now := time.Unix(1798400000, 0)
	h := http.Header{}
	if _, ok := codexLimits(h, now); ok {
		t.Error("no headers")
	}
	h.Set("X-Codex-Secondary-Used-Percent", "100")
	h.Set("X-Codex-Secondary-Window-Minutes", "1440")
	h.Set("X-Codex-Secondary-Reset-At", "1798452000")
	h.Set("X-Codex-Credits-Balance", "5")
	h.Set("X-Codex-Credits-Unlimited", "true")
	q, ok := codexLimits(h, now)
	if !ok || len(q.Windows) != 1 || q.Windows[0].Name != "1d" || q.Balance != nil {
		t.Fatalf("%+v", q)
	}
	if spent, until := q.Exhausted(now); !spent || until.Unix() != 1798452000 {
		t.Errorf("a spent window rests until it renews: %v %v", spent, until)
	}
	for d, want := range map[time.Duration]string{90 * time.Minute: "90m", 5 * time.Hour: "5h", 30 * 24 * time.Hour: "30d"} {
		if got := windowName(d); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
	if accountKey(uuid.Nil(), "a") == accountKey(uuid.Nil(), "b") || accountKey(uuid.Nil(), "a") != accountKey(uuid.Nil(), "a") {
		t.Error("account keys")
	}
}
