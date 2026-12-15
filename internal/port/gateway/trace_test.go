package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/weir/internal/application/inference"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

const (
	clientTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	clientParent = "00f067aa0ba902b7"
)

// traced is a gateway served as weir serves it: the server span outside
// the access log, upstream clients with client spans, and every span
// recorded.
type traced struct {
	*env
	spans *tracetest.SpanRecorder
	logs  *syncBuffer
	srv   *httptest.Server
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTraced(t *testing.T, providers []upstream.Provider, routes []routing.Route) *traced {
	t.Helper()
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	t.Cleanup(func() { _ = tp.Shutdown(t.Context()) })
	ins := telemetry.New(telemetry.WithTracerProvider(tp))
	logs := &syncBuffer{}
	logger := sl.New(logs, sl.Config{}, telemetry.LogMiddleware())
	e := newEnv(t, providers, routes, func(o *Options) {
		o.TracerProvider, o.Logger, o.now = tp, logger, time.Now
	})
	client := &http.Client{Transport: ins.HTTPTransport(nil)}
	e.gw.Apply(inference.Build(e.data, testWire, func(string) (*http.Client, error) { return client, nil }))
	srv := httptest.NewServer(ins.HTTP(sl.HTTPMiddleware(logger, sl.HTTPConfig{})(e.gw)))
	t.Cleanup(srv.Close)
	return &traced{env: e, spans: spans, logs: logs, srv: srv}
}

// post sends a request that continues the client's trace.
func (tr *traced) post(path, body string) response {
	tr.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, tr.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tr.key)
	req.Header.Set("Traceparent", "00-"+clientTrace+"-"+clientParent+"-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		tr.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return response{status: resp.StatusCode, header: resp.Header, body: string(data)}
}

func attr(s sdktrace.ReadOnlySpan, key attribute.Key) attribute.Value {
	for _, a := range s.Attributes() {
		if a.Key == key {
			return a.Value
		}
	}
	return attribute.Value{}
}

func children(spans []sdktrace.ReadOnlySpan, parent sdktrace.ReadOnlySpan) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range spans {
		if s.Parent().SpanID() == parent.SpanContext().SpanID() {
			out = append(out, s)
		}
	}
	return out
}

func TestTraceFollowsFailover(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	})
	good := newFake(t, openAIUpstream)
	tr := newTraced(t, []upstream.Provider{
		newProvider("a", "anthropic", map[string]string{"anthropic": bad.srv.URL}),
		newProvider("b", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))})

	if r := tr.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	spans := tr.spans.Ended()
	for _, s := range spans {
		if s.SpanContext().TraceID().String() != clientTrace {
			t.Errorf("span %q left the client's trace", s.Name())
		}
	}

	// server span → gateway span → one attempt span per target → the
	// upstream request's client span.
	var server sdktrace.ReadOnlySpan
	for _, s := range spans {
		if s.SpanKind() == trace.SpanKindServer {
			server = s
		}
	}
	if server == nil || server.Name() != "POST /v1/chat/completions" || server.Parent().SpanID().String() != clientParent ||
		attr(server, "http.route").AsString() != "/v1/chat/completions" {
		t.Fatalf("server span %v", server)
	}
	gw := children(spans, server)
	if len(gw) != 1 || gw[0].Name() != "gateway m" || attr(gw[0], attrRoute).AsString() != "m" ||
		attr(gw[0], attrAttempts).AsInt64() != 2 || attr(gw[0], attrMember).AsString() != "alice" || gw[0].Status().Code == codes.Error {
		t.Fatalf("gateway span %v", gw)
	}
	attempts := children(spans, gw[0])
	if len(attempts) != 2 {
		t.Fatalf("%d attempt spans", len(attempts))
	}
	first, second := attempts[0], attempts[1]
	if attr(first, attrAttempt).AsInt64() == 2 {
		first, second = second, first
	}
	for _, c := range []struct {
		span                     sdktrace.ReadOnlySpan
		provider, genAI, outcome string
	}{{first, "a", "anthropic", outcomeFailover}, {second, "b", "openai", outcomeSuccess}} {
		s := c.span
		if s.Name() != "chat up-model" || s.SpanKind() != trace.SpanKindClient || attr(s, attrWeirProvider).AsString() != c.provider ||
			attr(s, attrProvider).AsString() != c.genAI || attr(s, attrOutcome).AsString() != c.outcome ||
			attr(s, attrRequestModel).AsString() != "up-model" || attr(s, attrServerAddress).AsString() != "127.0.0.1" {
			t.Errorf("attempt span %s: %v", s.Name(), s.Attributes())
		}
		up := children(spans, s)
		if len(up) != 1 || up[0].SpanKind() != trace.SpanKindClient {
			t.Errorf("attempt %s has upstream spans %v", c.provider, up)
		}
	}
	if first.Status().Code != codes.Error || attr(first, attrErrorType).AsString() != "overloaded" || attr(first, attrCooldown).AsString() != "overload" {
		t.Errorf("failed attempt: %v %v", first.Status(), first.Attributes())
	}
	if attr(second, attrInputTokens).AsInt64() != 10 || attr(second, attrOutputTokens).AsInt64() != 5 || second.Status().Code == codes.Error {
		t.Errorf("answering attempt: %v", second.Attributes())
	}

	// The upstream received the trace, as the child of its client span.
	req, _ := good.request()
	if tp := req.Header.Get("Traceparent"); !strings.Contains(tp, clientTrace) {
		t.Errorf("upstream traceparent %q", tp)
	}
	// The usage record and every log record of the request carry it.
	if rec := tr.rec.last(t); rec.TraceID != clientTrace {
		t.Errorf("usage trace_id %q", rec.TraceID)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(tr.logs.String()), "\n") {
		if !strings.Contains(line, `"trace_id":"`+clientTrace+`"`) {
			t.Errorf("log without the trace: %s", line)
		}
	}
	if !strings.Contains(tr.logs.String(), `"request.path":"/v1/chat/completions"`) && !strings.Contains(tr.logs.String(), `"path":"/v1/chat/completions"`) {
		t.Errorf("no access log: %s", tr.logs.String())
	}
}

func TestTraceStreamEndsWithTheStream(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	tr := newTraced(t, []upstream.Provider{newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))})
	if r := tr.post("/v1/messages", fmt.Sprintf(messagesSSE, "m")); r.status != 200 || !strings.Contains(r.body, "hello stream") {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	var gw, at sdktrace.ReadOnlySpan
	for _, s := range tr.spans.Ended() {
		switch {
		case strings.HasPrefix(s.Name(), "gateway"):
			gw = s
		case attr(s, attrAttempt).AsInt64() == 1:
			at = s
		}
	}
	if gw == nil || at == nil {
		t.Fatal("spans missing")
	}
	if !attr(gw, attrRequestStream).AsBool() || attr(gw, attrFirstChunk).AsFloat64() <= 0 {
		t.Errorf("gateway span: %v", gw.Attributes())
	}
	if !attr(at, attrRequestStream).AsBool() || len(at.Events()) != 1 || at.Events()[0].Name != "first chunk" ||
		attr(at, attrMaxTokens).AsInt64() != 100 || attr(at, attrOutputTokens).AsInt64() != 5 {
		t.Errorf("attempt span: %v %v", at.Attributes(), at.Events())
	}
	if at.EndTime().Before(at.Events()[0].Time) || gw.EndTime().Before(at.EndTime()) {
		t.Error("a span ended before the stream")
	}
}

func TestTraceRecordsFailures(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 500, `{"error":{"message":"boom","type":"server_error"}}`)
	})
	tr := newTraced(t, []upstream.Provider{newProvider("a", "deepseek", map[string]string{"openai": bad.srv.URL})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	if r := tr.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 500 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	// A client's mistake is no span error.
	if r := tr.post("/v1/chat/completions", fmt.Sprintf(chatBody, "nope")); r.status != 404 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	var gws []sdktrace.ReadOnlySpan
	for _, s := range tr.spans.Ended() {
		if strings.HasPrefix(s.Name(), "gateway") {
			gws = append(gws, s)
		}
		if attr(s, attrAttempt).AsInt64() > 0 && (s.Status().Code != codes.Error || attr(s, attrProvider).AsString() != "deepseek") {
			t.Errorf("attempt %v %v", s.Status(), s.Attributes())
		}
	}
	if len(gws) != 2 || gws[0].Status().Code != codes.Error || attr(gws[0], attrErrorType).AsString() != "server" ||
		gws[1].Status().Code == codes.Error || gws[1].Name() != "gateway" {
		t.Errorf("gateway spans %v", gws)
	}
}

func TestProviderName(t *testing.T) {
	for _, c := range []struct{ preset, platform, dialect, want string }{
		{"anthropic", "", "anthropic", "anthropic"},
		{"gemini", "", "gemini", "gcp.gemini"},
		{"vertex", upstream.PlatformVertex, "anthropic", "gcp.vertex_ai"},
		{"bedrock", upstream.PlatformBedrock, "anthropic", "aws.bedrock"},
		{"azure-openai", upstream.PlatformAzure, "openai", "azure.ai.openai"},
		{"moonshot", "", "openai", "moonshot_ai"},
		{"xai", "", "openai", "x_ai"},
		{"zhipu", "", "openai", "zhipu"},
		{"openai-compatible", "", "responses", "openai"},
		{"", "", "anthropic", "anthropic"},
	} {
		if got := providerName(c.preset, c.platform, c.dialect); got != c.want {
			t.Errorf("%v: %q", c, got)
		}
	}
	for base, want := range map[string]string{"https://api.example.com/v1": "api.example.com:443", "http://h:8080": "h:8080", "http://h": "h:80"} {
		if h, p, ok := serverOf(base); !ok || fmt.Sprintf("%s:%d", h, p) != want {
			t.Errorf("%s: %s %d", base, h, p)
		}
	}
	if _, _, ok := serverOf("::"); ok {
		t.Error("bad URL has a server")
	}
}

func TestTraceRecordsUsageAndBreaks(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case strings.Contains(string(body), "break"):
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"up-model\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler) // the connection breaks mid-stream
		case strings.Contains(string(body), "wait"):
			<-r.Context().Done()
		default:
			writeBody(w, 200, `{"id":"msg_1","type":"message","role":"assistant","model":"up-model","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"cache_read_input_tokens":20,"cache_creation_input_tokens":30,"output_tokens":5}}`)
		}
	})
	tr := newTraced(t, []upstream.Provider{newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))})
	if r := tr.post("/v1/messages", fmt.Sprintf(messagesBody, "m")); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	tr.post("/v1/messages", `{"model":"m","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"break"}]}`)

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, tr.srv.URL+"/v1/messages",
		strings.NewReader(`{"model":"m","max_tokens":100,"messages":[{"role":"user","content":"wait"}]}`))
	req.Header.Set("Authorization", "Bearer "+tr.key)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(tr.spans.Ended()) < 12 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	var outcomes []string
	seen := 0
	for _, s := range tr.spans.Ended() {
		if attr(s, attrAttempt).AsInt64() == 0 {
			continue
		}
		outcomes = append(outcomes, attr(s, attrOutcome).AsString())
		switch {
		case attr(s, attrCacheRead).AsInt64() == 20:
			seen++
			if attr(s, attrCacheWrite).AsInt64() != 30 || attr(s, attrInputTokens).AsInt64() != 60 {
				t.Errorf("cached usage: %v", s.Attributes())
			}
		case attr(s, attrErrorType).AsString() == "stream":
			seen++
			if s.Status().Code != codes.Error {
				t.Errorf("broken stream: %v", s.Status())
			}
		}
	}
	slices.Sort(outcomes)
	if strings.Join(outcomes, ",") != "canceled,success,success" || seen != 2 {
		t.Errorf("outcomes %v", outcomes)
	}
}
