package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/lane"
	"github.com/luminyra/loom"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

func target(prov, model string, priority, weight int) routing.Target {
	return routing.Target{Provider: prov, Model: model, Priority: priority, Weight: weight}
}

func TestPassthroughOpenAI(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("gpt", routing.StrategyPriority, target("oa", "up-model", 0, 0))})

	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "gpt"))
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if got := dig(r.json, "choices", 0, "message", "content"); got != "hello from openai" {
		t.Errorf("content = %v", got)
	}
	// The body passes through with the model the client asked for.
	if got := dig(r.json, "model"); got != "gpt" {
		t.Errorf("model = %v, want the client's", got)
	}
	req, body := up.request()
	if got := req.Header.Get("Authorization"); got != "Bearer sk-oa" {
		t.Errorf("upstream Authorization = %q", got)
	}
	if body["model"] != "up-model" {
		t.Errorf("upstream model = %v", body["model"])
	}
	rec := e.rec.last(t)
	if rec.Status != 200 || rec.Provider != "oa" || rec.InputTokens != 10 || rec.OutputTokens != 5 || rec.Route != "gpt" {
		t.Errorf("record = %+v", rec)
	}
	// 10 × $3/M + 5 × $15/M = $0.000105
	if want := toll.Amount(105_000); rec.Cost != want {
		t.Errorf("cost = %v, want %v", rec.Cost, want)
	}
	if rec.MemberID == nil || *rec.MemberID != e.member.ID || rec.KeyID != e.keyRec.ID {
		t.Errorf("record owner = %v %v", rec.MemberID, rec.KeyID)
	}
	if r.header.Get("X-Request-Id") == "" {
		t.Error("no X-Request-Id")
	}
}

func TestTranslateAnthropicClientToOpenAI(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("claude-ish", routing.StrategyPriority, target("oa", "up-model", 0, 0))})

	r := e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesBody, "claude-ish"), map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if dig(r.json, "type") != "message" || dig(r.json, "content", 0, "text") != "hello from openai" {
		t.Errorf("response = %s", r.body)
	}
	if got := dig(r.json, "usage", "input_tokens"); got != float64(10) {
		t.Errorf("usage = %v", got)
	}
	_, body := up.request()
	if body["max_tokens"] == nil && body["max_completion_tokens"] == nil {
		t.Errorf("upstream request lost max_tokens: %v", body)
	}
}

func TestStreamOpenAIClientFromAnthropic(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	p := newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))})

	r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m"))
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if !strings.HasPrefix(r.header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("content type %q", r.header.Get("Content-Type"))
	}
	if !strings.Contains(r.body, "chat.completion.chunk") || !strings.Contains(r.body, "hello stream") || !strings.Contains(r.body, "[DONE]") {
		t.Errorf("stream = %s", r.body)
	}
	req, _ := up.request()
	if req.Header.Get("X-Api-Key") != "sk-an" || req.Header.Get("Authorization") != "" {
		t.Errorf("anthropic auth headers: %v", req.Header)
	}
	if req.Header.Get("Anthropic-Version") == "" {
		t.Error("no Anthropic-Version upstream")
	}
	rec := e.rec.last(t)
	if !rec.Stream || rec.InputTokens != 10 || rec.OutputTokens != 5 || rec.Cost == 0 {
		t.Errorf("record = %+v", rec)
	}
}

func TestStreamAnthropicPassthrough(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	p := newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))})
	r := e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesSSE, "m"), map[string]string{"Authorization": "Bearer " + e.key})
	if r.status != 200 || !strings.Contains(r.body, "event: message_stop") || !strings.Contains(r.body, "hello stream") {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if !strings.Contains(r.body, `"model":"m"`) || strings.Contains(r.body, "up-model") {
		t.Errorf("message_start does not name the route: %s", r.body)
	}
}

func TestResponsesClientToAnthropic(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	p := newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))})
	r := e.post("/v1/responses", fmt.Sprintf(responsesBody, "m"))
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if dig(r.json, "object") != "response" || !strings.Contains(r.body, "hello from anthropic") {
		t.Errorf("response = %s", r.body)
	}
}

func TestGeminiClient(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	gem := newFake(t, geminiUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL}),
		newProvider("gm", "gemini", map[string]string{"gemini": gem.srv.URL + "/v1beta"}),
	}, []routing.Route{
		newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0)),
		newRoute("g", routing.StrategyPriority, target("gm", "up-model", 0, 0)),
	})

	r := e.do(http.MethodPost, "/v1beta/models/m:generateContent", geminiBody, map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 200 || dig(r.json, "candidates", 0, "content", "parts", 0, "text") != "hello from anthropic" {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	_, body := up.request()
	if body["model"] != "up-model" {
		t.Errorf("upstream body = %v", body)
	}

	r = e.do(http.MethodPost, "/v1beta/models/m:streamGenerateContent?alt=sse&key="+e.key, geminiBody, nil)
	if r.status != 200 || !strings.Contains(r.body, "hello stream") {
		t.Fatalf("stream status %d: %s", r.status, r.body)
	}
	if _, body := up.request(); body["stream"] != true {
		t.Errorf("upstream stream = %v", body["stream"])
	}

	r = e.do(http.MethodPost, "/v1beta/models/g:generateContent", geminiBody, map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 200 || !strings.Contains(r.body, "hello from gemini") {
		t.Fatalf("gemini passthrough %d: %s", r.status, r.body)
	}
	req, _ := gem.request()
	if req.Header.Get("X-Goog-Api-Key") != "sk-gm" || !strings.HasSuffix(req.URL.Path, "/models/up-model:generateContent") {
		t.Errorf("gemini upstream %s %v", req.URL.Path, req.Header)
	}

	r = e.do(http.MethodPost, "/v1beta/models/m:countTokens", geminiBody, map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 200 || dig(r.json, "totalTokens") == nil {
		t.Errorf("countTokens %d: %s", r.status, r.body)
	}
	r = e.do(http.MethodPost, "/v1beta/models/m:embed", geminiBody, map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 404 {
		t.Errorf("unknown method status %d", r.status)
	}
}

func TestAuthentication(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("oa", "up-model", 0, 0))})
	body := fmt.Sprintf(chatBody, "m")
	for name, h := range map[string]map[string]string{
		"bearer":    {"Authorization": "Bearer " + e.key},
		"x-api-key": {"X-Api-Key": e.key},
		"goog":      {"X-Goog-Api-Key": e.key},
	} {
		if r := e.do(http.MethodPost, "/v1/chat/completions", body, h); r.status != 200 {
			t.Errorf("%s: status %d", name, r.status)
		}
	}
	// Only Gemini's API takes the key in the URL.
	if r := e.do(http.MethodPost, "/v1/chat/completions?key="+e.key, body, nil); r.status != 401 {
		t.Errorf("query key outside Gemini's API: status %d", r.status)
	}

	r := e.do(http.MethodPost, "/v1/chat/completions", body, map[string]string{"Authorization": "Bearer weir_nope_nope"})
	if r.status != 401 || dig(r.json, "error", "message") == nil {
		t.Errorf("bad key: %d %s", r.status, r.body)
	}
	r = e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesBody, "m"), nil)
	if r.status != 401 || dig(r.json, "type") != "error" || dig(r.json, "error", "type") != "authentication_error" {
		t.Errorf("anthropic-shaped 401: %d %s", r.status, r.body)
	}

	// A revoked key stops working once the cache forgets it.
	k := e.keyRec
	now := time.Now()
	k.RevokedAt = &now
	e.setKey(k)
	if r := e.post("/v1/chat/completions", body); r.status != 401 {
		t.Errorf("revoked key: status %d", r.status)
	}

	// A disabled member's keys stop working.
	k.RevokedAt = nil
	e.setKey(k)
	e.data.Members[0].Disabled = true
	e.apply()
	if r := e.post("/v1/chat/completions", body); r.status != 401 {
		t.Errorf("disabled member: status %d", r.status)
	}

	// An unreachable key store is a 503, not a 401.
	e.keys.mu.Lock()
	e.keys.err = errors.New("db down")
	e.keys.mu.Unlock()
	e.gw.ForgetKeys()
	if r := e.post("/v1/chat/completions", body); r.status != 503 {
		t.Errorf("store down: status %d", r.status)
	}
}

func TestRequestErrors(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("oa", "up-model", 0, 0)), newRoute("other", routing.StrategyPriority, target("oa", "x", 0, 0))})
	if r := e.post("/v1/chat/completions", `{not json`); r.status != 400 {
		t.Errorf("bad json: %d", r.status)
	}
	if r := e.post("/v1/chat/completions", `{"messages":[]}`); r.status != 400 {
		t.Errorf("no model: %d", r.status)
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "nope")); r.status != 404 {
		t.Errorf("unknown model: %d", r.status)
	}
	// Direct provider/model needs an admin key or allow_direct.
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "oa/up-model")); r.status != 404 {
		t.Errorf("direct as member: %d", r.status)
	}
	r := e.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "oa/up-model"), map[string]string{"Authorization": "Bearer " + e.admin})
	if r.status != 200 {
		t.Errorf("direct as admin: %d %s", r.status, r.body)
	}
	k := e.keyRec
	k.Allowed = []string{"m"}
	e.setKey(k)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "other")); r.status != 403 {
		t.Errorf("not allowed: %d", r.status)
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Errorf("allowed: %d", r.status)
	}
}

func TestBodyTooLarge(t *testing.T) {
	e := newEnv(t, nil, nil, func(o *Options) { o.MaxBodyBytes = 10 })
	for _, path := range []string{"/v1/chat/completions", "/v1/embeddings", "/v1/audio/speech"} {
		if r := e.post(path, fmt.Sprintf(chatBody, "m")); r.status != 413 || e.rec.last(t).Status != 413 {
			t.Errorf("%s: status %d, recorded %d", path, r.status, e.rec.last(t).Status)
		}
	}
}

func TestFailoverAndCooldown(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	})
	good := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "anthropic", map[string]string{"anthropic": bad.srv.URL}),
		newProvider("b", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))})

	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 200 || !strings.Contains(r.body, "hello from openai") {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Attempts != 2 || rec.Provider != "b" {
		t.Errorf("record = %+v", rec)
	}
	// The overloaded target cools down: the next request goes straight to b.
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if bad.calls.Load() != 1 {
		t.Errorf("overloaded target called %d times", bad.calls.Load())
	}
	e.clock.advance(11 * time.Second)
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if bad.calls.Load() != 2 {
		t.Errorf("after the cooldown the target was called %d times", bad.calls.Load())
	}
}

// Some providers report a failure in a body with status 200. It counts like
// one with the status it stands for, and never reaches the client as an
// empty answer.
func TestErrorInSuccessBody(t *testing.T) {
	setup := func(t *testing.T, body string) (*env, *fake, *fake) {
		a := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, body) })
		b := newFake(t, openAIUpstream)
		e := newEnv(t, []upstream.Provider{
			newProvider("a", "openai-compatible", map[string]string{"openai": a.srv.URL + "/v1"}),
			newProvider("b", "openai-compatible", map[string]string{"openai": b.srv.URL + "/v1"}),
		}, []routing.Route{
			newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 0, 0)),
			newRoute("only", routing.StrategyPriority, target("a", "up-model", 0, 0)),
		})
		return e, a, b
	}
	post := func(e *env, path, model string) response { return e.post(path, fmt.Sprintf(chatBody, model)) }
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		t.Run("rate limit "+path, func(t *testing.T) {
			e, a, b := setup(t, `{"error":{"message":"slow down","type":"rate_limit_error","code":"rate_limit_exceeded"}}`)
			for range 2 {
				if r := post(e, path, "m"); r.status != 200 {
					t.Fatalf("%d %s", r.status, r.body)
				}
			}
			if a.calls.Load() != 1 || b.calls.Load() != 2 {
				t.Errorf("calls %d %d: the credential was not cooled down", a.calls.Load(), b.calls.Load())
			}
		})
		t.Run("nobody else "+path, func(t *testing.T) {
			e, _, _ := setup(t, `{"error":{"message":"slow down","type":"rate_limit_error","code":"rate_limit_exceeded"}}`)
			if r := post(e, path, "only"); r.status != 429 || r.header.Get("Retry-After") == "" {
				t.Errorf("%d %v %s", r.status, r.header, r.body)
			}
			if rec := e.rec.last(t); rec.Status != 429 || rec.ErrorKind != "rate_limit" {
				t.Errorf("record %+v", rec)
			}
		})
		t.Run("invalid request "+path, func(t *testing.T) {
			e, a, b := setup(t, `{"error":{"message":"bad schema","type":"invalid_request_error"}}`)
			for range 2 {
				if r := post(e, path, "m"); r.status != 400 {
					t.Fatalf("%d %s", r.status, r.body)
				}
			}
			if a.calls.Load() != 2 || b.calls.Load() != 0 {
				t.Errorf("calls %d %d", a.calls.Load(), b.calls.Load())
			}
		})
	}
}

func TestRateLimitCooldownFromHeaders(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Retry-After", "20")
		writeBody(w, 429, `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
	})
	e := newEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("oa", "up-model", 0, 0))})
	r := e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesBody, "m"), map[string]string{"X-Api-Key": e.key})
	if r.status != 429 || dig(r.json, "type") != "error" || dig(r.json, "error", "type") != "rate_limit_error" {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if r.header.Get("Retry-After") != "20" {
		t.Errorf("Retry-After = %q", r.header.Get("Retry-After"))
	}
	// While cooling down weir answers itself.
	e.clock.advance(5 * time.Second)
	r = e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 429 || up.calls.Load() != 1 {
		t.Fatalf("cooling: status %d, calls %d", r.status, up.calls.Load())
	}
	if r.header.Get("Retry-After") != "15" {
		t.Errorf("cooling Retry-After = %q", r.header.Get("Retry-After"))
	}
	e.clock.advance(16 * time.Second)
	up.setHandler(openAIUpstream)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Errorf("after cooldown: %d", r.status)
	}
}

func TestUnauthorizedDisablesCredential(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 401, `{"error":{"message":"invalid api key","type":"invalid_request_error"}}`)
	})
	good := newFake(t, openAIUpstream)
	pa := newProvider("a", "openai-compatible", map[string]string{"openai": bad.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{pa, newProvider("b", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
	select {
	case <-e.dis.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("credential not disabled")
	}
	if len(e.dis.creds) != 1 || e.dis.creds[0] != pa.ID || len(e.dis.ids) != 0 {
		t.Errorf("disabled credentials %v, providers %v", e.dis.creds, e.dis.ids)
	}
	e.clock.advance(time.Hour)
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if bad.calls.Load() != 1 {
		t.Errorf("disabled credential called %d times", bad.calls.Load())
	}
	if rec := e.rec.last(t); rec.Credential != upstream.DefaultCredential || rec.Provider != "b" {
		t.Errorf("record %+v", rec)
	}

	// A provider without credentials is turned off itself.
	bare := newProvider("bare", "openai-compatible", map[string]string{"openai": bad.srv.URL + "/v1"})
	bare.Credential = ""
	e.data.Providers = append(e.data.Providers, bare)
	e.data.Routes = append(e.data.Routes, newRoute("bare", routing.StrategyPriority, target("bare", "up-model", 0, 0)))
	e.apply()
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "bare")); r.status != 401 {
		t.Fatalf("bare: status %d", r.status)
	}
	<-e.dis.ch
	if len(e.dis.ids) != 1 || e.dis.ids[0] != bare.ID {
		t.Errorf("disabled providers %v", e.dis.ids)
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "bare")); r.status != 503 {
		t.Errorf("disabled provider: status %d", r.status)
	}
}

func TestBadRequestDoesNotFailOver(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"error":{"message":"messages: too long","type":"invalid_request_error"}}`)
	})
	good := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": bad.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))})
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 400 || good.calls.Load() != 0 || strings.Contains(r.body, "too long") {
		t.Errorf("status %d, other target calls %d: %s", r.status, good.calls.Load(), r.body)
	}
}

func TestServerErrorsAndNoProvider(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 500, `{"error":{"message":"boom","type":"server_error"}}`)
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": bad.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0)), newRoute("ghost", routing.StrategyPriority, target("zz", "x", 0, 0))})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 500 {
		t.Errorf("status %d: %s", r.status, r.body)
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "ghost")); r.status != 400 {
		t.Errorf("no provider: status %d", r.status)
	}
	// An unreachable upstream fails over to nothing: 503.
	bad.srv.Close()
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 503 && r.status != 500 {
		t.Errorf("down: status %d: %s", r.status, r.body)
	}
}

func TestWeightedAndSticky(t *testing.T) {
	a, b := newFake(t, openAIUpstream), newFake(t, openAIUpstream)
	rt := newRoute("m", routing.StrategyWeighted, target("a", "up-model", 0, 1), target("b", "up-model", 0, 3))
	rt.Sticky, rt.Stickiness = true, routing.StickySession
	n := 0
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": a.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": b.srv.URL + "/v1"}),
	}, []routing.Route{rt}, func(o *Options) { o.rnd = func(k int) int { n++; return (n * 7) % k } })
	for range 6 {
		e.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "m"), map[string]string{"Authorization": "Bearer " + e.key, "X-Session-Id": "s1"})
	}
	if s := e.rec.last(t).Session; s != "s1" {
		t.Errorf("recorded session %q", s)
	}
	if a.calls.Load() != 0 && b.calls.Load() != 0 {
		t.Errorf("a sticky session moved: a=%d b=%d", a.calls.Load(), b.calls.Load())
	}
	// Another instance sends the session to the same target, with no
	// shared state.
	first := e.rec.last(t).Provider
	other := newEnv(t, e.data.Providers, []routing.Route{rt})
	other.adopt(e)
	other.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "m"), map[string]string{"Authorization": "Bearer " + e.key, "X-Session-Id": "s1"})
	if got := other.rec.last(t).Provider; got != first {
		t.Errorf("other instance chose %s, first chose %s", got, first)
	}
	// Sessions spread over the targets.
	seen := map[string]bool{}
	for i := range 40 {
		e.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "m"), map[string]string{"Authorization": "Bearer " + e.key, "X-Session-Id": strconv.Itoa(i)})
		seen[e.rec.last(t).Provider] = true
	}
	if len(seen) != 2 {
		t.Errorf("sessions all went to %v", seen)
	}
}

func TestKeyRateLimit(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	k := e.keyRec
	k.RPM = 1
	e.setKey(k)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("first: %d", r.status)
	}
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 429 || e.rec.last(t).ErrorKind != "key_rate_limit" {
		t.Errorf("second: %d %s", r.status, r.body)
	}
}

func TestBudgetExceeded(t *testing.T) {
	up := newFake(t, openAIUpstream)
	var tracker *budget.Tracker
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))},
		func(o *Options) {
			var err error
			tracker, err = budget.New(&budget.MemoryStore{}, budget.Config{})
			if err != nil {
				t.Fatal(err)
			}
			o.Budget = tracker
		})
	t.Cleanup(func() { _ = tracker.Close() })
	// $0.01 a day for alice: the first request's estimate fits, its cost
	// is settled, and a large request no longer fits.
	e.setBudget(spend.Budget{Subject: spend.Subject(spend.SubjectMember, e.member.ID.String()), Limits: []spend.Limit{{Window: "day", Max: toll.Cent}}})
	e.apply()
	if r := e.post("/v1/chat/completions", fmt.Sprintf(messagesBody, "m")); r.status != 200 {
		t.Fatalf("first: %d %s", r.status, r.body)
	}
	spent, err := tracker.Spent(context.Background(), spend.Subject(spend.SubjectMember, e.member.ID.String()), budget.Day)
	if err != nil || spent.Spent != 105_000 || spent.Reserved != 0 {
		t.Errorf("spent = %+v, %v", spent, err)
	}
	// 660 output tokens fit the limit alone but not with what was spent:
	// Retry-After says when the window frees enough.
	fits := `{"model":"m","max_tokens":660,"messages":[{"role":"user","content":"hi"}]}`
	r := e.do(http.MethodPost, "/v1/messages", fits, map[string]string{"X-Api-Key": e.key})
	if r.status != 429 || dig(r.json, "error", "type") != "rate_limit_error" || r.header.Get("Retry-After") == "" {
		t.Fatalf("over budget: %d %v %s", r.status, r.header, r.body)
	}
	// A request that can never fit gets no Retry-After.
	big := `{"model":"m","max_tokens":100000,"messages":[{"role":"user","content":"hi"}]}`
	r = e.do(http.MethodPost, "/v1/messages", big, map[string]string{"X-Api-Key": e.key})
	if r.status != 429 || r.header.Get("Retry-After") != "" {
		t.Fatalf("never fits: %d %v %s", r.status, r.header, r.body)
	}
	// Nor does one whose cost overflows pass for free.
	for _, limit := range []string{"9223372036854775807", "9000000000000000000", "3000000000"} {
		r = e.do(http.MethodPost, "/v1/messages", strings.Replace(big, "100000", limit, 1), map[string]string{"X-Api-Key": e.key})
		if r.status != 429 || r.header.Get("Retry-After") != "" {
			t.Fatalf("max_tokens %s: %d %v %s", limit, r.status, r.header, r.body)
		}
	}
	if !strings.Contains(r.body, "alice") {
		t.Errorf("message does not name the member: %s", r.body)
	}
	if e.rec.last(t).ErrorKind != "budget" || up.calls.Load() != 1 {
		t.Errorf("record %+v, upstream calls %d", e.rec.last(t), up.calls.Load())
	}
	// A failed request releases its hold.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"error":{"message":"bad","type":"invalid_request_error"}}`)
	})
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	spent, _ = tracker.Spent(context.Background(), spend.Subject(spend.SubjectMember, e.member.ID.String()), budget.Day)
	if spent.Spent != 105_000 || spent.Reserved != 0 {
		t.Errorf("after a failure spent = %+v", spent)
	}
}

func TestModelsList(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m1", routing.StrategyPriority, target("a", "x", 0, 0)), newRoute("m2", routing.StrategyPriority, target("a", "y", 0, 0))})
	k := e.keyRec
	k.Allowed = []string{"m1"}
	e.setKey(k)
	r := e.do(http.MethodGet, "/v1/models", "", map[string]string{"Authorization": "Bearer " + e.key})
	if r.status != 200 || dig(r.json, "object") != "list" || dig(r.json, "data", 0, "id") != "m1" || dig(r.json, "data", 1) != nil {
		t.Errorf("openai list %d: %s", r.status, r.body)
	}
	r = e.do(http.MethodGet, "/v1/models", "", map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 200 || dig(r.json, "data", 0, "type") != "model" {
		t.Errorf("anthropic list %d: %s", r.status, r.body)
	}
	r = e.do(http.MethodGet, "/v1beta/models", "", map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 200 || dig(r.json, "models", 0, "name") != "models/m1" {
		t.Errorf("gemini list %d: %s", r.status, r.body)
	}
	if r := e.do(http.MethodGet, "/v1/models", "", nil); r.status != 401 {
		t.Errorf("anonymous list %d", r.status)
	}
}

func TestCountTokens(t *testing.T) {
	an := newFake(t, anthropicUpstream)
	oa := newFake(t, openAIUpstream)
	gm := newFake(t, geminiUpstream)
	rs := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.URL.Path != "/v1/responses/input_tokens" {
			writeBody(w, 404, `{"error":{"message":"not found","type":"invalid_request_error"}}`)
			return
		}
		writeBody(w, 200, `{"object":"response.input_tokens","input_tokens":9}`)
	})
	e := newEnv(t, []upstream.Provider{
		newProvider("an", "anthropic", map[string]string{"anthropic": an.srv.URL}),
		newProvider("oa", "openai-compatible", map[string]string{"openai": oa.srv.URL + "/v1"}),
		newProvider("gm", "gemini", map[string]string{"gemini": gm.srv.URL + "/v1beta"}),
		newProvider("rs", "openai", map[string]string{"responses": rs.srv.URL + "/v1"}),
	}, []routing.Route{
		newRoute("c", routing.StrategyPriority, target("an", "up-model", 0, 0)),
		newRoute("o", routing.StrategyPriority, target("oa", "x", 0, 0)),
		newRoute("g", routing.StrategyPriority, target("gm", "gem-model", 0, 0)),
		newRoute("r", routing.StrategyPriority, target("rs", "resp-model", 0, 0)),
		// The chat-only target has no counter; the next one counts.
		newRoute("mixed", routing.StrategyPriority, target("oa", "x", 10, 0), target("an", "up-model", 0, 0)),
	})
	anthropicKey := map[string]string{"X-Api-Key": e.key}
	geminiKey := map[string]string{"X-Goog-Api-Key": e.key}
	bearer := map[string]string{"Authorization": "Bearer " + e.key}

	r := e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "c"), anthropicKey)
	if r.status != 200 || dig(r.json, "input_tokens") != float64(42) || r.header.Get(CountHeader) != "upstream" {
		t.Errorf("forwarded %d %v: %s", r.status, r.header, r.body)
	}
	if _, body := an.request(); body["model"] != "up-model" || body["max_tokens"] != nil {
		t.Errorf("anthropic count body %v", body)
	}
	r = e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "o"), anthropicKey)
	if r.status != 200 || dig(r.json, "input_tokens") == nil || r.header.Get(CountHeader) != "estimate" {
		t.Errorf("estimated %d %v: %s", r.status, r.header, r.body)
	}
	if oa.calls.Load() != 0 {
		t.Errorf("chat-only upstream asked to count")
	}
	r = e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "mixed"), anthropicKey)
	if dig(r.json, "input_tokens") != float64(42) {
		t.Errorf("mixed %d: %s", r.status, r.body)
	}

	// Anthropic to Gemini: translated and wrapped.
	r = e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "g"), anthropicKey)
	if r.status != 200 || dig(r.json, "input_tokens") != float64(17) || r.header.Get(CountHeader) != "upstream" {
		t.Errorf("anthropic to gemini %d: %s", r.status, r.body)
	}
	req, body := gm.request()
	if !strings.HasSuffix(req.URL.Path, "/models/gem-model:countTokens") || dig(body, "generateContentRequest", "model") != "models/gem-model" ||
		dig(body, "generateContentRequest", "contents", 0, "parts", 0, "text") != "hi" {
		t.Errorf("gemini count %s %v", req.URL.Path, body)
	}

	// Gemini to Anthropic, answered in Gemini's shape, and the wrapped
	// form of the request.
	r = e.do(http.MethodPost, "/v1beta/models/c:countTokens", geminiBody, geminiKey)
	if r.status != 200 || dig(r.json, "totalTokens") != float64(42) || r.header.Get(CountHeader) != "upstream" {
		t.Errorf("gemini to anthropic %d: %s", r.status, r.body)
	}
	r = e.do(http.MethodPost, "/v1beta/models/g:countTokens", `{"generateContentRequest":`+geminiBody+`}`, geminiKey)
	if r.status != 200 || dig(r.json, "totalTokens") != float64(17) {
		t.Errorf("gemini wrapped %d: %s", r.status, r.body)
	}

	// The Responses API's counter.
	r = e.do(http.MethodPost, "/v1/responses/input_tokens", `{"model":"r","input":"hi","stream":true,"max_output_tokens":10}`, bearer)
	if r.status != 200 || dig(r.json, "input_tokens") != float64(9) || dig(r.json, "object") != "response.input_tokens" {
		t.Errorf("responses %d: %s", r.status, r.body)
	}
	if _, body := rs.request(); body["model"] != "resp-model" || body["stream"] != nil || body["max_output_tokens"] != nil {
		t.Errorf("responses count body %v", body)
	}
	r = e.do(http.MethodPost, "/v1/responses/input_tokens", fmt.Sprintf(responsesBody, "c"), bearer)
	if dig(r.json, "input_tokens") != float64(42) {
		t.Errorf("responses to anthropic %d: %s", r.status, r.body)
	}

	// Errors: no model, an unknown one, an upstream failure.
	if r := e.do(http.MethodPost, "/v1/messages/count_tokens", `{"messages":[]}`, anthropicKey); r.status != 400 {
		t.Errorf("no model %d", r.status)
	}
	if r := e.do(http.MethodPost, "/v1/responses/input_tokens", fmt.Sprintf(responsesBody, "nope"), bearer); r.status != 404 {
		t.Errorf("unknown model %d", r.status)
	}
	an.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 500, `{}`) })
	r = e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "c"), anthropicKey)
	if r.status != 200 || r.header.Get(CountHeader) != "estimate" {
		t.Errorf("after an upstream error %d %v", r.status, r.header)
	}
}

func TestResetAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		h    http.Header
		want time.Duration
		ok   bool
	}{
		{http.Header{"Retry-After": {"7"}}, 7 * time.Second, true},
		{http.Header{"Retry-After": {now.Add(time.Minute).Format(http.TimeFormat)}}, time.Minute, true},
		{http.Header{"Anthropic-Ratelimit-Requests-Remaining": {"0"}, "Anthropic-Ratelimit-Requests-Reset": {now.Add(30 * time.Second).Format(time.RFC3339)}}, 30 * time.Second, true},
		{http.Header{"X-Ratelimit-Reset-Requests": {"1m30s"}}, 90 * time.Second, true},
		{http.Header{}, 0, false},
	} {
		got, ok := resetAfter(tc.h, now)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%v: got %v %v, want %v %v", tc.h, got, ok, tc.want, tc.ok)
		}
	}
}

func TestUnpricedModel(t *testing.T) {
	up := newFake(t, openAIUpstream)
	var tracker *budget.Tracker
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{
			newRoute("free", routing.StrategyPriority, target("a", "no-price", 0, 0)),
			newRoute("mixed", routing.StrategyPriority, target("a", "no-price", 0, 0), target("a", "up-model", 0, 1)),
		},
		func(o *Options) {
			var err error
			tracker, err = budget.New(&budget.MemoryStore{}, budget.Config{})
			if err != nil {
				t.Fatal(err)
			}
			o.Budget = tracker
		})
	t.Cleanup(func() { _ = tracker.Close() })
	unpriced := func() []inference.UnpricedTarget { // apart from searches
		return slices.DeleteFunc(e.gw.Unpriced(time.Now()), func(u inference.UnpricedTarget) bool { return u.Refused == inference.RefusedSearch && !u.Fallback })
	}
	if got := unpriced(); len(got) != 2 || got[0].Model != "no-price" || got[0].Fallback {
		t.Errorf("unpriced = %+v", got)
	}
	// Without a budget an unpriced model is served and recorded unpriced.
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "free")); r.status != 200 || !e.rec.last(t).Unpriced {
		t.Fatalf("unbudgeted: %d %s", r.status, r.body)
	}
	e.setBudget(spend.Budget{Subject: spend.Subject(spend.SubjectKey, e.keyRec.ID), Limits: []spend.Limit{{Window: "day", Max: toll.Dollar}}})
	e.apply()
	r := e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesBody, "free"), map[string]string{"X-Api-Key": e.key})
	if r.status != 403 || dig(r.json, "error", "type") != "permission_error" || !strings.Contains(r.body, "no price") || e.rec.last(t).ErrorKind != "unpriced" {
		t.Fatalf("budgeted: %d %s", r.status, r.body)
	}
	// A priced target of the same route still serves.
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "mixed")); r.status != 200 || e.rec.last(t).UpstreamModel != "up-model" {
		t.Fatalf("mixed: %d %s", r.status, r.body)
	}
	// A fallback price lets the budgeted key through.
	e.prices.SetFallback(&toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: toll.DollarPerMillion, toll.OutputTokens: toll.DollarPerMillion}})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "free")); r.status != 200 || !e.rec.last(t).Unpriced || e.rec.last(t).Cost == 0 {
		t.Fatalf("fallback: %d %s %+v", r.status, r.body, e.rec.last(t))
	}
	if got := unpriced(); len(got) != 2 || !got[0].Fallback {
		t.Errorf("unpriced with fallback = %+v", got)
	}
	// A price without an output rate is not a full one.
	e.prices.SetModels([]routing.Model{{Name: "no-price", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1}}}})
	if got := unpriced(); len(got) != 3 || !got[0].Partial || got[0].Fallback || got[2].Partial {
		t.Errorf("partly priced = %+v", got)
	}
}

// The list names every target some request of a charging application is
// refused with, and the gateway refuses just those.
func TestUnpricedNamesWhatIsRefused(t *testing.T) {
	up := newFake(t, openAIUpstream)
	speech := newRoute("say", routing.StrategyPriority, target("a", "tts", 0, 0))
	speech.Kind = routing.KindSpeech
	quiet := newRoute("quiet", routing.StrategyPriority, target("a", "up-model", 0, 0))
	quiet.WebSearch = upstream.WebSearchOff
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("chat", routing.StrategyPriority, target("a", "up-model", 0, 0)), quiet, speech},
		func(o *Options) { o.Ledger = recorderLedger{o.Recorder} })
	e.keys.durable = true
	price := func(name string, meters ...toll.Meter) routing.Model {
		p := toll.Price{Rates: map[toll.Meter]toll.Rate{}}
		for _, m := range meters {
			p.Rates[m] = toll.DollarPerMillion
		}
		return routing.Model{Name: name, Price: &p}
	}
	list := func() map[string]string {
		got := map[string]string{}
		for _, u := range e.gw.Unpriced(time.Now()) {
			got[u.Route] = u.Refused
		}
		return got
	}
	const search = `{"model":%q,"web_search_options":{},"messages":[{"role":"user","content":"hi"}]}`
	e.prices.SetModels([]routing.Model{price("up-model", toll.InputTokens, toll.OutputTokens), price("tts", toll.InputTokens, toll.AudioOutputTokens)})
	if got := list(); len(got) != 2 || got["chat"] != "web_search" || got["say"] != "plain_audio" {
		t.Errorf("listed %v", got)
	}
	for model, status := range map[string]int{"chat": 403, "quiet": 200} {
		if r := e.post("/v1/chat/completions", fmt.Sprintf(search, model)); r.status != status {
			t.Errorf("a search with %s: %d %s", model, r.status, r.body)
		}
	}
	e.prices.SetModels([]routing.Model{price("up-model", toll.InputTokens, toll.OutputTokens, toll.WebSearchCalls), price("tts", toll.InputCharacters)})
	if got := list(); len(got) != 0 {
		t.Errorf("with a full price %v", got)
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(search, "chat")); r.status != 200 {
		t.Errorf("a priced search: %d %s", r.status, r.body)
	}
}

func TestUncertainDispatchDoesNotReplay(t *testing.T) {
	lost := newFake(t, func(http.ResponseWriter, *http.Request, []byte) { panic(http.ErrAbortHandler) })
	second := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": lost.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": second.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))})
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 500 || lost.calls.Load() != 1 || second.calls.Load() != 0 || e.rec.last(t).ErrorKind != "uncertain" {
		t.Fatalf("unexpected replay %d %s %+v", r.status, r.body, e.rec.last(t))
	}
}

func TestGatewayBounds(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		writeBody(w, 400, "{\"error\":{\"message\":\"org-secret\"}}")
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	if e.gw.fwd.IdleTimeout != 3*time.Minute {
		t.Error("no stream idle timeout")
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); strings.Contains(r.body, "org-secret") {
		t.Error("leaked provider error")
	}
	k := e.keyRec
	k.RPM = 1
	e.setKey(k)
	for _, status := range []int{200, 429} {
		if r := e.post("/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "m")); r.status != status {
			t.Errorf("count %d want %d", r.status, status)
		}
	}
	now := time.Now()
	e.gw.o.now = func() time.Time { return now }
	for i := 1; i <= 300; i++ {
		k.ID = fmt.Sprintf("key-%d", i)
		k.RPM = i
		if !e.gw.limit(t.Context(), &k) {
			t.Fatalf("rejected key %d", i)
		}
		if i == 1 && e.gw.limit(t.Context(), &k) {
			t.Fatal("lost per-key burst limit")
		}
	}
	now = now.Add(limiterIdle + time.Second)
	if !e.gw.limit(t.Context(), &k) || len(e.gw.limiters) != 1 || e.gw.limitOrder.Len() != 1 {
		t.Fatal("idle keys not reclaimed")
	}
}

func TestTruncatedStream(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n")
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m"))
	if strings.Contains(r.body, "[DONE]") || !strings.Contains(r.body, "partial") || !strings.Contains(r.body, "upstream stream failed") || e.rec.last(t).ErrorKind != "stream" {
		t.Fatalf("truncated %s %+v", r.body, e.rec.last(t))
	}
}

func TestOversizeReleasesBudget(t *testing.T) {
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		block := make([]byte, 1<<20)
		for range 64 {
			_, _ = w.Write(block)
		}
		_, _ = w.Write([]byte{1})
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0)), kindRoute("emb", routing.KindEmbedding, target("a", "up-model", 0, 0))}, func(o *Options) { o.Budget = tracker })
	sub := spend.Subject(spend.SubjectMember, e.member.ID.String())
	e.setBudget(spend.Budget{Subject: sub, Limits: []spend.Limit{{Window: "day", Max: toll.Dollar}}})
	e.apply()
	for path, body := range map[string]string{"/v1/chat/completions": fmt.Sprintf(chatBody, "m"), "/v1/embeddings": "{\"model\":\"emb\",\"input\":\"hello\"}"} {
		r := e.post(path, body)
		sp, err := tracker.Spent(t.Context(), sub, budget.Day)
		if r.status != 502 || e.rec.last(t).ErrorKind != "response_too_large" || err != nil || sp.Reserved != 0 {
			t.Errorf("%s status %d %+v %+v", path, r.status, e.rec.last(t), sp)
		}
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineWriter) SetWriteDeadline(d time.Time) error {
	w.deadlines = append(w.deadlines, d)
	return nil
}
func TestStreamingDeadlines(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(fmt.Sprintf(chatStream, "m")))
	req.Header.Set("Authorization", "Bearer "+e.key)
	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	e.gw.ServeHTTP(w, req)
	if len(w.deadlines) < 4 || w.deadlines[0].IsZero() || !w.deadlines[len(w.deadlines)-1].IsZero() {
		t.Fatalf("deadlines %v status %d", w.deadlines, w.Code)
	}
}

func TestStreamHealthAndClassification(t *testing.T) {
	for _, tc := range []struct {
		err       error
		transport lane.ErrorKind
		kind      string
		failure   bool
	}{
		{loom.ErrTruncated, lane.ProtocolError, "stream", false},
		{loom.ErrTruncated, lane.Reset, "stream", true},
		{loom.ErrTruncated, lane.Timeout, "stream", true},
		{&loom.Error{Kind: loom.ErrorInvalidRequest}, lane.ProtocolError, "invalid_request", false},
		{&loom.Error{Kind: loom.ErrorServer}, lane.ProtocolError, "server", true},
	} {
		if k, f := streamOutcome(tc.err, tc.transport); k != tc.kind || f != tc.failure {
			t.Errorf("%v got %s %t", tc, k, f)
		}
	}
	for _, tc := range []struct{ event, kind string }{
		{"{\"choices\":[{\"finish_reason\":\"stop\"}]}", ""},
		{"{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"bad\"}}", "invalid_request"},
	} {
		up := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", tc.event)
		})
		e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
		e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m"))
		if got := e.rec.last(t).ErrorKind; got != tc.kind {
			t.Errorf("%s got %s", tc.event, got)
		}
	}
}

func TestCredentialPriceRate(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	p := newProvider("a", "anthropic-compatible", map[string]string{"anthropic": up.srv.URL})
	p.Credential = ""
	p.Credentials = []upstream.Credential{{ID: uuid.NewV7(), ProviderID: p.ID, Label: "half", Secret: "sk", PriceRate: "0.5"}}
	var tracker *budget.Tracker
	e := newEnv(t, []upstream.Provider{p},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))},
		func(o *Options) {
			var err error
			tracker, err = budget.New(&budget.MemoryStore{}, budget.Config{})
			if err != nil {
				t.Fatal(err)
			}
			o.Budget = tracker
		})
	t.Cleanup(func() { _ = tracker.Close() })
	sub := spend.Subject(spend.SubjectMember, e.member.ID.String())
	e.setBudget(spend.Budget{Subject: sub, Limits: []spend.Limit{{Window: "day", Max: toll.Dollar}}})
	e.apply()
	if r := e.post("/v1/chat/completions", fmt.Sprintf(messagesBody, "m")); r.status != 200 {
		t.Fatalf("status %d %s", r.status, r.body)
	}
	// Half of 10 × $3/M + 5 × $15/M.
	if rec := e.rec.last(t); rec.Cost != 52_500 || rec.Credential != "half" {
		t.Errorf("cost %v of %q", rec.Cost, rec.Credential)
	}
	if sp, err := tracker.Spent(t.Context(), sub, budget.Day); err != nil || sp.Spent != 52_500 {
		t.Errorf("settled %+v %v", sp, err)
	}
}

// A provider's message is cut between characters, and what clients send
// is recorded as valid UTF-8: PostgreSQL refuses anything else.
func TestTruncatedTextIsUTF8(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 401, `{"error":{"message":"x`+strings.Repeat("密钥无效", 30)+`"}}`)
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	e.do(http.MethodPost, "/v1/chat/completions", fmt.Sprintf(chatBody, "m"), map[string]string{"Authorization": "Bearer " + e.key,
		"User-Agent": "x" + strings.Repeat("密", 100), "X-Session-Id": "x" + strings.Repeat("密", 100)})
	<-e.dis.ch
	e.dis.mu.Lock()
	why := e.dis.why[0]
	e.dis.mu.Unlock()
	if !utf8.ValidString(why) || !strings.Contains(why, "密钥无效") {
		t.Errorf("reason %q", why)
	}
	rec := e.rec.last(t)
	if !utf8.ValidString(rec.UserAgent) || !utf8.ValidString(rec.Session) || len(rec.UserAgent) != 256 || len(rec.Session) != 127 {
		t.Errorf("user agent %q, session %q", rec.UserAgent, rec.Session)
	}
}

// A failover to a dearer target holds what that target may cost, or skips
// it when the budget has no room for it.
func TestFailoverRaisesReservation(t *testing.T) {
	const body = `{"model":"m","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`
	for _, tc := range []struct {
		name      string
		limit     toll.Amount
		status    int
		kind      string
		calls     int64
		skippedBy string
	}{
		{"fits", toll.Dollar, 200, "", 1, ""},
		{"does not fit", toll.Dollar / 100, 429, "budget", 0, "budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cheap := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				writeBody(w, 500, `{"error":{"message":"down"}}`)
			})
			var tracker *budget.Tracker
			var sub string
			reserved := toll.Amount(-1)
			dear := newFake(t, func(w http.ResponseWriter, r *http.Request, b []byte) {
				if s, err := tracker.Spent(r.Context(), sub, budget.Day); err == nil {
					reserved = s.Reserved
				}
				openAIUpstream(w, r, b)
			})
			e := newEnv(t, []upstream.Provider{
				newProvider("a", "openai-compatible", map[string]string{"openai": cheap.srv.URL + "/v1"}),
				newProvider("b", "openai-compatible", map[string]string{"openai": dear.srv.URL + "/v1"}),
			}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "dear", 1, 0))},
				func(o *Options) {
					var err error
					if tracker, err = budget.New(&budget.MemoryStore{}, budget.Config{}); err != nil {
						t.Fatal(err)
					}
					o.Budget = tracker
				})
			t.Cleanup(func() { _ = tracker.Close() })
			rate := func(in, out toll.Rate) *toll.Price {
				return &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: in * toll.DollarPerMillion, toll.OutputTokens: out * toll.DollarPerMillion}}
			}
			e.prices.SetModels([]routing.Model{{Name: "up-model", Price: rate(3, 15)}, {Name: "dear", Price: rate(300, 1500)}})
			sub = spend.Subject(spend.SubjectKey, e.keyRec.ID)
			e.setBudget(spend.Budget{Subject: sub, Limits: []spend.Limit{{Window: "day", Max: tc.limit}}})
			e.apply()

			r := e.post("/v1/chat/completions", body)
			rec := e.rec.last(t)
			if r.status != tc.status || rec.ErrorKind != tc.kind || int64(dear.calls.Load()) != tc.calls {
				t.Fatalf("status %d %q, %d calls: %s", r.status, rec.ErrorKind, dear.calls.Load(), r.body)
			}
			if tc.calls > 0 && reserved < 150*toll.Dollar/1000 {
				t.Errorf("reserved %v at the dearer target", reserved)
			}
			if tc.skippedBy != "" && !slices.ContainsFunc(rec.RoutingEvents, func(ev usage.RoutingEvent) bool {
				return ev.Action == "skip" && ev.Reason == tc.skippedBy && ev.Provider == "b"
			}) {
				t.Errorf("routing events %+v", rec.RoutingEvents)
			}
			// Nothing stays held.
			s, err := tracker.Spent(t.Context(), sub, budget.Day)
			if err != nil || s.Reserved != 0 || s.Spent != rec.Cost {
				t.Errorf("spent %+v, cost %v, %v", s, rec.Cost, err)
			}
		})
	}
}
