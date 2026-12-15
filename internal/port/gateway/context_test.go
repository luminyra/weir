package gateway

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/application/inference"
)

// longChat is a Chat Completions request of about n input tokens.
func longChat(model string, n int) string {
	return fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":%q}]}`, model, strings.Repeat("word ", n*4/5))
}

func TestContextWindowRouting(t *testing.T) {
	small := newFake(t, openAIUpstream)
	big := newFake(t, openAIUpstream)
	e := newRoutedEnv(t, []upstream.Provider{
		newProvider("small", "openai-compatible", map[string]string{"openai": small.srv.URL + "/v1"}),
		newProvider("big", "openai-compatible", map[string]string{"openai": big.srv.URL + "/v1"}),
		newProvider("unknown", "openai-compatible", map[string]string{"openai": big.srv.URL + "/v1"}),
	}, []routing.Route{
		newRoute("m", routing.StrategyPriority, target("small", "small-model", 10, 0), target("big", "big-model", 0, 0)),
		newRoute("tight", routing.StrategyPriority, target("small", "small-model", 0, 0)),
		newRoute("open", routing.StrategyPriority, target("unknown", "mystery-model", 0, 0)),
	}, func(r *inference.RouterOptions) {
		c := &catalog.Catalog{}
		c.Set(map[string]catalog.Info{"big-model": {Context: 100_000}})
		r.Catalog = c
	})
	e.data.Models = []routing.Model{{Name: "small-model", ContextWindow: 1000}}
	e.apply()

	// A short request takes the preferred target.
	if r := e.post("/v1/chat/completions", longChat("m", 100)); r.status != 200 || e.rec.last(t).Provider != "small" {
		t.Fatalf("short: %d %+v", r.status, e.rec.last(t))
	}
	// A long one skips the window it does not fit, without asking it.
	calls := small.calls.Load()
	if r := e.post("/v1/chat/completions", longChat("m", 2000)); r.status != 200 || e.rec.last(t).Provider != "big" {
		t.Fatalf("long: %d %+v", r.status, e.rec.last(t))
	}
	if small.calls.Load() != calls {
		t.Error("asked a target whose window the request exceeds")
	}
	// max_tokens counts: 900 input tokens and 500 output do not fit 1000.
	if r := e.post("/v1/chat/completions", `{"model":"tight","max_tokens":500,"messages":[{"role":"user","content":"`+strings.Repeat("word ", 400)+`"}]}`); r.status != 400 {
		t.Errorf("max_tokens: %d", r.status)
	}
	// When no target fits weir answers 400 in the client's API and names
	// the limit.
	r := e.do(http.MethodPost, "/v1/messages", `{"model":"tight","max_tokens":10,"messages":[{"role":"user","content":"`+strings.Repeat("word ", 2000)+`"}]}`,
		map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 400 || dig(r.json, "type") != "error" || !strings.Contains(r.body, "1000 tokens") || !strings.Contains(r.body, "context window") {
		t.Errorf("too long: %d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.ErrorKind != "context_window" {
		t.Errorf("record %+v", rec)
	}
	// An unknown window fits.
	if r := e.post("/v1/chat/completions", longChat("open", 50_000)); r.status != 200 {
		t.Errorf("unknown window: %d", r.status)
	}
}

func TestTooLongFailsOverToLargerWindow(t *testing.T) {
	tooLongAnswer := func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`)
	}
	short := newFake(t, tooLongAnswer)
	same := newFake(t, tooLongAnswer)
	long := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("short", "anthropic", map[string]string{"anthropic": short.srv.URL}),
		newProvider("same", "anthropic", map[string]string{"anthropic": same.srv.URL}),
		newProvider("long", "openai-compatible", map[string]string{"openai": long.srv.URL + "/v1"}),
	}, []routing.Route{
		newRoute("m", routing.StrategyPriority, target("short", "claude-a", 10, 0), target("long", "big-model", 0, 0)),
		newRoute("n", routing.StrategyPriority, target("short", "claude-a", 10, 0), target("same", "claude-b", 0, 0)),
	})
	e.data.Models = []routing.Model{{Name: "claude-a", ContextWindow: 200_000}, {Name: "claude-b", ContextWindow: 200_000}, {Name: "big-model", ContextWindow: 1_000_000}}
	e.apply()
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 200 || e.rec.last(t).Provider != "long" || e.rec.last(t).Attempts != 2 {
		t.Errorf("failover: %d %+v", r.status, e.rec.last(t))
	}
	// No larger window: the upstream's 400 goes back at once.
	r = e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "n"))
	if r.status != 400 || !strings.Contains(r.body, "prompt is too long") || same.calls.Load() != 0 {
		t.Errorf("no larger window: %d %s, %d calls", r.status, r.body, same.calls.Load())
	}
}

func TestDefaultMaxTokensFromOutputLimit(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	e := newRoutedEnv(t, []upstream.Provider{newProvider("a", "anthropic", map[string]string{"anthropic": up.srv.URL})},
		[]routing.Route{
			newRoute("known", routing.StrategyPriority, target("a", "claude-known", 0, 0)),
			newRoute("huge", routing.StrategyPriority, target("a", "claude-huge", 0, 0)),
			newRoute("tight", routing.StrategyPriority, target("a", "claude-tight", 0, 0)),
			newRoute("plain", routing.StrategyPriority, target("a", "claude-plain", 0, 0)),
		}, func(r *inference.RouterOptions) {
			c := &catalog.Catalog{}
			c.Set(map[string]catalog.Info{"claude-known": {Context: 200_000, Output: 16_000}, "claude-huge": {Context: 1_000_000, Output: 128_000}})
			r.Catalog = c
		}, func(o *Options) { o.MaxOutputTokens = 50_000 })
	e.data.Models = []routing.Model{{Name: "claude-tight", ContextWindow: 1_000, MaxOutputTokens: 64_000}}
	e.apply()
	for _, c := range []struct {
		route string
		want  float64
	}{
		{"known", 16_000},   // the model's output limit
		{"huge", 50_000},    // capped at MaxOutputTokens
		{"tight", 950 - 15}, // capped at the room the input leaves: 61 bytes
		{"plain", 8192},     // unknown: the default
	} {
		if r := e.post("/v1/chat/completions", `{"model":"`+c.route+`","messages":[{"role":"user","content":"hi"}]}`); r.status != 200 {
			t.Fatalf("%s: %d %s", c.route, r.status, r.body)
		}
		_, body := up.request()
		if body["max_tokens"] != c.want {
			t.Errorf("%s: max_tokens %v, want %v", c.route, body["max_tokens"], c.want)
		}
	}
	// The client's own limit stands.
	e.post("/v1/chat/completions", `{"model":"known","max_tokens":77,"messages":[{"role":"user","content":"hi"}]}`)
	if _, body := up.request(); body["max_tokens"] != float64(77) {
		t.Errorf("client max_tokens: %v", body["max_tokens"])
	}
}

func TestEstimateTokens(t *testing.T) {
	text := `{"messages":[{"role":"user","content":"` + strings.Repeat("abcd", 1000) + `"}]}`
	if n := estimateTokens([]byte(text)); n < 1000 || n > 1100 {
		t.Errorf("text: %d", n)
	}
	raw := make([]byte, 300_000)
	_, _ = rand.Read(raw)
	img := base64.StdEncoding.EncodeToString(raw)
	withImage := `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + img + `"}},` +
		`{"type":"image","source":{"type":"base64","data":"` + img + `"}}]}]}`
	if n := estimateTokens([]byte(withImage)); n < 2*blobTokens || n > 2*blobTokens+100 {
		t.Errorf("images: %d", n)
	}
	if n := estimateTokens([]byte("not json")); n != 2 {
		t.Errorf("not JSON: %d", n)
	}
	if isBlob(strings.Repeat("a b", 500)) || isBlob(strings.Repeat("ab", 600)) || !isBlob(strings.Repeat("aB9/", 300)) {
		t.Error("isBlob")
	}
}

func TestTooLong(t *testing.T) {
	for msg, want := range map[string]bool{
		"prompt is too long: 1 tokens > 0 maximum":                      true,
		"This model's maximum context length is 128000 tokens":          true,
		"Input is too long for requested model.":                        true,
		"input length and `max_tokens` exceed context limit: 1 + 2 > 2": true,
		"Request exceeds the context window":                            true,
		"messages: too long":                                            false,
		"max_tokens: must be at most 8192":                              false,
	} {
		if got := tooLong(400, msg); got != want {
			t.Errorf("%q: %v", msg, got)
		}
	}
	if tooLong(500, "prompt is too long") {
		t.Error("a 500 is not too long")
	}
}
