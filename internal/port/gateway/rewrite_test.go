package gateway

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestRewriteRules(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	p := newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})
	p.Rewrite = []rewrite.Rule{
		{Set: map[string]jsontext.Value{"thinking": jsontext.Value(`{"type":"enabled","budget_tokens":1024}`)}, Headers: map[string]string{"X-Team": "core"}},
		{Models: []string{"other-*"}, Set: map[string]jsontext.Value{"never": jsontext.Value(`1`)}},
	}
	rt := newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))
	rt.Rewrite = []rewrite.Rule{
		{Dialects: []string{"anthropic"}, Default: map[string]jsontext.Value{"temperature": jsontext.Value(`0.2`), "top_k": jsontext.Value(`5`)}, Cap: map[string]float64{"max_tokens": 2000}},
		{Dialects: []string{"openai"}, Set: map[string]jsontext.Value{"never": jsontext.Value(`1`)}},
		{Headers: map[string]string{"X-Team": "route", "X-Drop": ""}},
	}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt}, func(o *Options) { o.AutoCache = true })

	r := e.post("/v1/chat/completions", `{"model":"m","max_tokens":9000,"top_k":40,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`)
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	req, sent := up.request()
	if dig(sent, "thinking", "budget_tokens") != 1024.0 || dig(sent, "temperature") != 0.2 || dig(sent, "max_tokens") != 2000.0 || sent["never"] != nil {
		t.Errorf("upstream body %v", sent)
	}
	// The provider's rules come after the route's.
	if req.Header.Get("X-Team") != "core" {
		t.Errorf("header %q", req.Header.Get("X-Team"))
	}
	// One message: only the system prompt is marked.
	if dig(sent, "system", 0, "cache_control", "type") != "ephemeral" || dig(sent, "messages", 0, "content", 0, "cache_control") != nil {
		t.Errorf("breakpoints %v", sent)
	}
}

func TestRewriteNestedRoutes(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := newProvider("o", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	inner := newRoute("inner", routing.StrategyPriority, target("o", "up-model", 0, 0))
	inner.Rewrite = []rewrite.Rule{{Set: map[string]jsontext.Value{"reasoning_effort": jsontext.Value(`"low"`), "x": jsontext.Value(`"inner"`)}}}
	outer := newRoute("outer", routing.StrategyPriority, routing.Target{Route: "inner"})
	outer.Rewrite = []rewrite.Rule{{Set: map[string]jsontext.Value{"x": jsontext.Value(`"outer"`), "y": jsontext.Value(`true`)}}}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{inner, outer}, func(o *Options) { o.AutoCache = true })

	if r := e.post("/v1/chat/completions", `{"model":"outer","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"},{"role":"user","content":"again"}]}`); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	_, sent := up.request()
	if sent["x"] != "inner" || sent["y"] != true || sent["reasoning_effort"] != "low" {
		t.Errorf("upstream body %v", sent)
	}
	// Automatic breakpoints are for Anthropic upstreams alone.
	if _, body := up.request(); strings.Contains(string(up.body), "cache_control") {
		t.Errorf("breakpoints on an OpenAI request: %v", body)
	}
}

func TestAutoCacheOff(t *testing.T) {
	up := newFake(t, anthropicUpstream)
	p := newProvider("an", "anthropic", map[string]string{"anthropic": up.srv.URL})
	rt := newRoute("m", routing.StrategyPriority, target("an", "up-model", 0, 0))
	rt.Rewrite = []rewrite.Rule{{Models: []string{"up-*"}, AutoCache: new(false)}}
	plain := newRoute("plain", routing.StrategyPriority, target("an", "up-model", 0, 0))
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt, plain}, func(o *Options) { o.AutoCache = true })

	const body = `{"model":"%s","max_tokens":10,"system":"sys","messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`
	if r := e.do(http.MethodPost, "/v1/messages", strings.Replace(body, "%s", "m", 1), map[string]string{"x-api-key": e.key}); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if strings.Contains(string(up.body), "cache_control") {
		t.Errorf("breakpoints though the route turned them off: %s", up.body)
	}
	if r := e.do(http.MethodPost, "/v1/messages", strings.Replace(body, "%s", "plain", 1), map[string]string{"x-api-key": e.key}); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if n := strings.Count(string(up.body), `"cache_control"`); n != 3 {
		t.Errorf("%d breakpoints: %s", n, up.body)
	}
}

func TestCacheBreakpoints(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
		n              int
	}{
		{"client marked", `{"system":"s","messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}}]},{"role":"assistant","content":"b"}]}`, "", 0},
		{"one message", `{"messages":[{"role":"user","content":"a"}]}`, "", 0},
		{"tools and system",
			`{"tools":[{"name":"a"},{"name":"b","input_schema":{"type":"object"}}],"system":[{"type":"text","text":"s1"},{"type":"text","text":"s2"}],"messages":[{"role":"user","content":"a"}]}`,
			`{"tools":[{"name":"a"},{"name":"b","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}}],"system":[{"type":"text","text":"s1"},{"type":"text","text":"s2","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"a"}]}`, 2},
		{"conversation",
			`{"system":"s","messages":[{"role":"user","content":"q1"},{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"x"},{"type":"tool_use","id":"t1","name":"f","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"r"},{"type":"text","text":""}]}]}`,
			`{"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"q1","cache_control":{"type":"ephemeral"}}]},{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"x"},{"type":"tool_use","id":"t1","name":"f","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"r","cache_control":{"type":"ephemeral"}},{"type":"text","text":""}]}]}`, 3},
		{"assistant last",
			`{"messages":[{"role":"user","content":"q"},{"role":"assistant","content":[{"type":"thinking","thinking":"t"}]}]}`,
			`{"messages":[{"role":"user","content":[{"type":"text","text":"q","cache_control":{"type":"ephemeral"}}]},{"role":"assistant","content":[{"type":"thinking","thinking":"t"}]}]}`, 1},
		{"at most four",
			`{"tools":[{"name":"a"}],"system":"s","messages":[{"role":"user","content":"1"},{"role":"assistant","content":"2"},{"role":"user","content":"3"}]}`,
			`{"tools":[{"name":"a","cache_control":{"type":"ephemeral"}}],"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"1","cache_control":{"type":"ephemeral"}}]},{"role":"assistant","content":"2"},{"role":"user","content":[{"type":"text","text":"3","cache_control":{"type":"ephemeral"}}]}]}`, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, n, err := cacheBreakpoints([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want == "" {
				want = tc.in
			}
			if n != tc.n || string(out) != want {
				t.Errorf("%d breakpoints\ngot  %s\nwant %s", n, out, want)
			}
		})
	}
}

func TestTokenRoom(t *testing.T) {
	for _, tc := range []struct {
		cur, prev int64
		elapsed   time.Duration
		ok        bool
		wait      time.Duration
	}{
		{0, 0, 0, true, 0},
		{50, 100, 30 * time.Second, true, 0},                 // 50 + 50 < 101
		{50, 100, 15 * time.Second, false, 15 * time.Second}, // 50 + 75 ≥ 100: room when prev's weight is 1/2, at 30s
		{100, 0, 10 * time.Second, false, 50 * time.Second},  // next window, at once 100 × 1 ≥ 100: then 0s more
		{200, 0, 0, false, 90 * time.Second},                 // next window, 200 × (1 − t) < 100 at 30s
	} {
		limit := 100
		if tc.cur == 50 && tc.ok {
			limit = 101
		}
		ok, wait := tokenRoom(limit, tc.cur, tc.prev, tc.elapsed)
		if ok != tc.ok || (!ok && wait != max(tc.wait, time.Second)) {
			t.Errorf("%+v: %v %v", tc, ok, wait)
		}
	}
}

func TestTokenLimit(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := newProvider("o", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("o", "up-model", 0, 0))},
		func(o *Options) { o.DefaultTPM = 1000 })
	k := e.keyRec
	k.TPM = 20
	e.setKey(k)
	counted := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			n, _ := e.gw.tokens.store.Load(context.Background(), counterKey(k.ID, e.clock.now().Unix()/60))
			if n == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("counted %d tokens, want %d", n, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	const body = `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	// Each answer uses 10 input and 5 output tokens.
	for i, want := range []int64{15, 30} {
		if r := e.post("/v1/chat/completions", body); r.status != 200 {
			t.Fatalf("request %d: %d %s", i, r.status, r.body)
		}
		counted(want)
	}
	r := e.post("/v1/chat/completions", body)
	if r.status != 429 || r.header.Get("Retry-After") == "" || !strings.Contains(r.body, "token rate limit") {
		t.Fatalf("over the limit: %d %v %s", r.status, r.header, r.body)
	}
	if rec := e.rec.last(t); rec.ErrorKind != "key_token_limit" || up.calls.Load() != 2 {
		t.Errorf("record %+v, %d upstream calls", rec, up.calls.Load())
	}
	// Another key has its own count; a key without its own limit takes
	// the default.
	other, _ := e.newKey(e.member.ID, false)
	if r := e.do(http.MethodPost, "/v1/chat/completions", body, map[string]string{"Authorization": "Bearer " + other}); r.status != 200 {
		t.Fatalf("other key: %d %s", r.status, r.body)
	}
	// Two minutes on, both windows are behind.
	e.clock.advance(2 * time.Minute)
	if r := e.post("/v1/chat/completions", body); r.status != 200 {
		t.Fatalf("after the window: %d %s", r.status, r.body)
	}
}

func TestTokenLimitOff(t *testing.T) {
	e := &Gateway{o: Options{}}
	if e.tpm(&access.Key{}) != 0 || e.tpm(&access.Key{TPM: 5}) != 5 {
		t.Error("tpm")
	}
	e.o.DefaultTPM = 7
	if e.tpm(&access.Key{}) != 7 {
		t.Error("default tpm")
	}
}
