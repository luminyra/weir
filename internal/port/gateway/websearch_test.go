package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// searchPrice prices up-model's searches at $10 a thousand.
func searchPrice(e *env) {
	e.prices.SetModels([]routing.Model{{Name: "up-model", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
		toll.InputTokens: 3 * toll.DollarPerMillion, toll.OutputTokens: 15 * toll.DollarPerMillion,
		toll.WebSearchCalls: 10_000 * toll.DollarPerMillion,
	}}}})
}

const (
	searchChat     = `{"model":"web","messages":[{"role":"user","content":"真实问题"}],"weir_web_search":{"force":true}}`
	searchChatSSE  = `{"model":"web","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"真实问题"}],"weir_web_search":{"force":true}}`
	responsesReply = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"up-model","output":[` +
		`{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"真实问题","sources":[{"type":"url","url":"https://example.com/a","title":"A"}]}},` +
		`{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"答案见 A。","annotations":[{"type":"url_citation","start_index":3,"end_index":5,"url":"https://example.com/a","title":"A"}]}]}],` +
		`"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":15}}`
)

// responsesSearchUpstream answers like OpenAI's Responses API with a web
// search, as a body or a stream.
func responsesSearchUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.URL.Path != "/v1/responses" {
		writeBody(w, 404, `{"error":{"message":"not found"}}`)
		return
	}
	if !isStream(body) {
		writeBody(w, 200, responsesReply)
		return
	}
	writeSSE(w,
		`data: {"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":1,"status":"in_progress","model":"up-model","output":[]}}`,
		`data: {"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"type":"web_search_call","id":"ws_1","status":"in_progress"}}`,
		`data: {"type":"response.output_item.done","sequence_number":2,"output_index":0,"item":{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"真实问题","sources":[{"type":"url","url":"https://example.com/a","title":"A"}]}}}`,
		`data: {"type":"response.output_item.added","sequence_number":3,"output_index":1,"item":{"type":"message","id":"msg_1","status":"in_progress","role":"assistant","content":[]}}`,
		`data: {"type":"response.content_part.added","sequence_number":4,"output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"","annotations":[]}}`,
		`data: {"type":"response.output_text.delta","sequence_number":5,"output_index":1,"content_index":0,"item_id":"msg_1","delta":"答案见 A。"}`,
		`data: {"type":"response.output_text.annotation.added","sequence_number":6,"output_index":1,"content_index":0,"item_id":"msg_1","annotation_index":0,"annotation":{"type":"url_citation","start_index":3,"end_index":5,"url":"https://example.com/a","title":"A"}}`,
		`data: {"type":"response.content_part.done","sequence_number":7,"output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"答案见 A。","annotations":[{"type":"url_citation","start_index":3,"end_index":5,"url":"https://example.com/a","title":"A"}]}}`,
		`data: {"type":"response.output_item.done","sequence_number":8,"output_index":1,"item":{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"答案见 A。","annotations":[{"type":"url_citation","start_index":3,"end_index":5,"url":"https://example.com/a","title":"A"}]}]}}`,
		`data: {"type":"response.completed","sequence_number":9,"response":`+responsesReply+`}`)
}

func searchEnv(t *testing.T, p upstream.Provider, routeMode string) *env {
	t.Helper()
	rt := newRoute("web", routing.StrategyPriority, target(p.Name, "up-model", 0, 0))
	rt.WebSearch = routeMode
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt})
	searchPrice(e)
	return e
}

// A Chat Completions client asks weir to search; weir sends OpenAI's
// Responses web_search tool and answers in Chat Completions with the
// citations as annotations and the report, and prices the search.
func TestWebSearchChatToResponses(t *testing.T) {
	up := newFake(t, responsesSearchUpstream)
	e := searchEnv(t, newProvider("oai", "openai", map[string]string{"responses": up.srv.URL + "/v1"}), "")
	r := e.post("/v1/chat/completions", searchChat)
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	_, body := up.request()
	if jsonText(body["tools"]) != `[{"type":"web_search"}]` || body["tool_choice"] != "required" || jsonText(body["include"]) != `["web_search_call.action.sources"]` {
		t.Errorf("upstream body %s", jsonText(body))
	}
	if _, ok := body[websearch.Member]; ok {
		t.Error("the extension went upstream")
	}
	if dig(r.json, "choices", 0, "message", "content") != "答案见 A。" ||
		dig(r.json, "choices", 0, "message", "annotations", 0, "url_citation", "url") != "https://example.com/a" {
		t.Errorf("answer %s", r.body)
	}
	if dig(r.json, websearch.Member, "searches") != float64(1) || dig(r.json, websearch.Member, "sources", 0, "url") != "https://example.com/a" ||
		dig(r.json, websearch.Member, "citations", 0, "text") != " A" || dig(r.json, websearch.Member, "adapter") != "responses" ||
		dig(r.json, websearch.Member, "model") != "up-model" {
		t.Errorf("report %s", jsonText(r.json[websearch.Member]))
	}
	if dig(r.json, websearch.Member, "raw") != nil {
		t.Error("raw payload without asking")
	}
	rec := e.rec.last(t)
	// 10 × $3/M + 5 × $15/M + 1 × $10/K = $0.010105
	if rec.WebSearchCalls != 1 || rec.Cost != toll.Amount(10_105_000) || rec.UpstreamDialect != "responses" {
		t.Errorf("record searches %d cost %v dialect %s", rec.WebSearchCalls, rec.Cost, rec.UpstreamDialect)
	}

	// The raw payload, asked for by header.
	r = e.do(http.MethodPost, "/v1/chat/completions", searchChat, map[string]string{"Authorization": "Bearer " + e.key, websearch.RawHeader: "1"})
	if dig(r.json, websearch.Member, "raw", "responses", 0, "id") != "resp_1" {
		t.Errorf("raw %s", jsonText(r.json[websearch.Member]))
	}
}

func TestWebSearchStreamsCitations(t *testing.T) {
	up := newFake(t, responsesSearchUpstream)
	e := searchEnv(t, newProvider("oai", "openai", map[string]string{"responses": up.srv.URL + "/v1"}), "")
	r := e.post("/v1/chat/completions", searchChatSSE)
	if r.status != 200 || !strings.Contains(r.body, `"annotations":[{"type":"url_citation"`) {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	report := strings.Index(r.body, "event: weir_web_search\ndata: ")
	done := strings.LastIndex(r.body, "data: [DONE]")
	if report < 0 || done < report || strings.Count(r.body, "[DONE]") != 1 {
		t.Errorf("the report must come before [DONE]: %s", r.body)
	}
	if !strings.Contains(r.body[report:], `"searches":1`) {
		t.Errorf("report %s", r.body[report:])
	}
	if rec := e.rec.last(t); rec.WebSearchCalls != 1 || !rec.Stream {
		t.Errorf("record %+v", rec)
	}

	// A Responses client passes through, with its own events and body.
	r = e.post("/v1/responses", `{"model":"web","stream":true,"input":"q","tools":[{"type":"web_search"}]}`)
	if r.status != 200 || !strings.Contains(r.body, "response.output_text.annotation.added") || strings.Contains(r.body, websearch.Member) {
		t.Errorf("responses stream %s", r.body)
	}
	_, body := up.request()
	if body["include"] != nil || jsonText(body["tools"]) != `[{"type":"web_search"}]` {
		t.Errorf("upstream %s", jsonText(body))
	}
	// With the extension, weir completes the tool as the vendor needs.
	r = e.post("/v1/responses", `{"model":"web","stream":true,"input":"q","tools":[{"type":"web_search"}],"weir_web_search":{}}`)
	_, body = up.request()
	if r.status != 200 || jsonText(body["include"]) != `["web_search_call.action.sources"]` || !strings.Contains(r.body, "event: weir_web_search") {
		t.Errorf("upstream %s: %s", jsonText(body), r.body)
	}
	if rec := e.rec.last(t); rec.WebSearchCalls != 1 {
		t.Errorf("passthrough searches %d", rec.WebSearchCalls)
	}

	// An Anthropic client gets the search as server tool blocks.
	r = e.do(http.MethodPost, "/v1/messages", `{"model":"web","max_tokens":100,"messages":[{"role":"user","content":"q"}],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`,
		map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 200 || dig(r.json, "content", 0, "type") != "server_tool_use" || dig(r.json, "content", 1, "type") != "web_search_tool_result" {
		t.Errorf("anthropic %s", r.body)
	}
}

// A same-dialect request without weir's extension passes through as it
// came.
func TestWebSearchPassthroughUnchanged(t *testing.T) {
	up := newFake(t, responsesSearchUpstream)
	e := searchEnv(t, newProvider("oai", "openai", map[string]string{"responses": up.srv.URL + "/v1"}), "")
	in := `{"model":"web","input":"q","tools":[{"type":"web_search","search_context_size":"low"}],"include":["x"]}`
	r := e.post("/v1/responses", in)
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	_, body := up.request()
	if jsonText(body["tools"]) != `[{"search_context_size":"low","type":"web_search"}]` || jsonText(body["include"]) != `["x"]` {
		t.Errorf("upstream %s", jsonText(body))
	}
	if r.body != strings.Replace(responsesReply, `"model":"up-model"`, `"model":"web"`, 1) {
		t.Errorf("the answer changed: %s", r.body)
	}
}

// zhipuUpstream answers like Zhipu with its web_search sources.
func zhipuUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	writeBody(w, 200, `{"id":"glm-answer","model":"glm","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"参考资料[ref_7]。"}}],"web_search":[{"refer":"ref_7","title":"官方资料","link":"https://source.example"}],"usage":{"prompt_tokens":12,"completion_tokens":8}}`)
}

func TestWebSearchBufferedVendor(t *testing.T) {
	up := newFake(t, zhipuUpstream)
	e := searchEnv(t, newProvider("glm", "zhipu", map[string]string{"openai": up.srv.URL + "/api/paas/v4"}), "")
	r := e.post("/v1/chat/completions", searchChat)
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	req, body := up.request()
	if req.URL.Path != "/api/paas/v4/chat/completions" || !strings.Contains(jsonText(body["tools"]), `"search_engine":"search_pro"`) || body["stream"] != false {
		t.Errorf("upstream %s %s", req.URL.Path, jsonText(body))
	}
	if dig(r.json, "choices", 0, "message", "annotations", 0, "url_citation", "start_index") != float64(4) ||
		dig(r.json, websearch.Member, "citations", 0, "text") != "[ref_7]" {
		t.Errorf("answer %s", r.body)
	}
	if rec := e.rec.last(t); rec.WebSearchCalls != 1 || rec.Cost != toll.Amount(10_156_000) {
		t.Errorf("record %d %v", rec.WebSearchCalls, rec.Cost)
	}

	// Streamed to a Responses client, replayed from the whole answer.
	r = e.post("/v1/responses", `{"model":"web","stream":true,"input":"q","tools":[{"type":"web_search"}]}`)
	for _, want := range []string{"response.output_text.annotation.added", `"type":"web_search_call"`, "response.completed", "event: weir_web_search"} {
		if want == "event: weir_web_search" {
			if strings.Contains(r.body, want) {
				t.Error("a report the client did not ask for")
			}
			continue
		}
		if !strings.Contains(r.body, want) {
			t.Errorf("stream lacks %s: %s", want, r.body)
		}
	}

	// A vendor error in a 200 body reaches the client as an error.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"error":{"code":"1302","message":"limit of org-secret"}}`)
	})
	r = e.post("/v1/chat/completions", searchChat)
	if strings.Contains(r.body, "org-secret") || strings.Contains(r.body, "1302") {
		t.Errorf("leaked vendor error %s", r.body)
	}
	if r.status != 429 || r.header.Get("Retry-After") != "30" || e.rec.last(t).ErrorKind != "rate_limit" {
		t.Errorf("vendor error %d %s %s", r.status, r.body, e.rec.last(t).ErrorKind)
	}
}

// Kimi's builtin $web_search: weir echoes the call back and Kimi
// answers; the client sees one answer with its search.
func TestWebSearchKimiLoop(t *testing.T) {
	var turns atomic.Int32
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req struct {
			Messages []map[string]any `json:"messages"`
			Tools    []map[string]any `json:"tools"`
		}
		_ = json.Unmarshal(body, &req)
		if r.Header.Get("Authorization") != "Bearer sk-kimi" || jsonText(req.Tools) != `[{"function":{"name":"$web_search"},"type":"builtin_function"}]` {
			writeBody(w, 400, `{"error":{"message":"bad request","type":"invalid_request_error"}}`)
			return
		}
		if turns.Add(1) == 1 {
			writeBody(w, 200, `{"id":"k1","model":"kimi","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"ws_1","type":"builtin_function","function":{"name":"$web_search","arguments":"{\"search_result\":{\"search_id\":\"s\"},\"query\":\"真实问题\"}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
			return
		}
		last := req.Messages[len(req.Messages)-1]
		if last["role"] != "tool" || last["name"] != "$web_search" || !strings.Contains(fmt.Sprint(last["content"]), "search_id") {
			writeBody(w, 400, `{"error":{"message":"no echo","type":"invalid_request_error"}}`)
			return
		}
		writeBody(w, 200, `{"id":"k2","model":"kimi","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"答案"}}],"usage":{"prompt_tokens":30,"completion_tokens":5}}`)
	})
	e := searchEnv(t, newProvider("kimi", "moonshot", map[string]string{"openai": up.srv.URL + "/v1"}), "")
	r := e.do(http.MethodPost, "/v1/chat/completions", strings.Replace(searchChatSSE, `"force":true`, `"force":true,"raw":true`, 1), map[string]string{"Authorization": "Bearer " + e.key})
	if r.status != 200 || !strings.Contains(r.body, `"content":"答案"`) || turns.Load() != 2 {
		t.Fatalf("status %d turns %d: %s", r.status, turns.Load(), r.body)
	}
	if !strings.Contains(r.body, `"raw":{"responses":[{"id":"k1"`) || !strings.Contains(r.body, `"queries":["真实问题"]`) || !strings.Contains(r.body, `"model":"kimi"`) {
		t.Errorf("raw record missing: %s", r.body)
	}
	rec := e.rec.last(t)
	if rec.WebSearchCalls != 1 || rec.InputTokens != 40 || rec.OutputTokens != 7 {
		t.Errorf("record %+v", rec)
	}

	// A forced search the model skipped is a failure, not an answer.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"id":"k0","model":"kimi","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"from memory"}}]}`)
	})
	r = e.post("/v1/chat/completions", searchChat)
	if r.status != 502 || e.rec.last(t).ErrorKind != upstream.SearchMissing || dig(r.json, "error", "code") != upstream.SearchMissing ||
		jsonText(dig(r.json, "error", websearch.Member)) != `{"adapter":"kimi","code":"web_search_missing"}` {
		t.Errorf("no search %d %s %s", r.status, r.body, e.rec.last(t).ErrorKind)
	}

	// An upstream error in the second call reaches the client.
	turns.Store(0)
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, body []byte) {
		if turns.Add(1) == 1 {
			writeBody(w, 200, `{"id":"k1","model":"kimi","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"ws_1","type":"builtin_function","function":{"name":"$web_search","arguments":"{}"}}]}}]}`)
			return
		}
		writeBody(w, 400, `{"error":{"message":"too long","type":"invalid_request_error"}}`)
	})
	r = e.post("/v1/chat/completions", searchChat)
	if r.status != 400 || strings.Contains(r.body, "too long") || !strings.Contains(r.body, providerRejected) {
		t.Errorf("loop error %d %s", r.status, r.body)
	}
	// An admin reads the provider's own message.
	turns.Store(0)
	r = e.do(http.MethodPost, "/v1/chat/completions", searchChat, map[string]string{"Authorization": "Bearer " + e.admin})
	if r.status != 400 || !strings.Contains(r.body, "too long") {
		t.Errorf("loop error for an admin %d %s", r.status, r.body)
	}
}

// DeepSeek: weir runs the search the model asks for at the search API.
func TestWebSearchToolLoop(t *testing.T) {
	var searches atomic.Int32
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Path == "/v1/tools/search" {
			searches.Add(1)
			writeBody(w, 200, `{"results":[{"url":"https://source.example/1","title":"One"}]}`)
			return
		}
		if !strings.Contains(string(body), `"role":"tool"`) {
			writeBody(w, 200, `{"id":"d1","model":"ds","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"q\"}"}}]}}]}`)
			return
		}
		writeBody(w, 200, `{"id":"d2","model":"ds","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"见 [ref_1]。"}}]}`)
	})
	e := searchEnv(t, newProvider("ds", "deepseek", map[string]string{"openai": up.srv.URL + "/v1"}), "")
	r := e.do(http.MethodPost, "/v1/messages", `{"model":"web","max_tokens":100,"messages":[{"role":"user","content":"q"}],"tools":[{"type":"web_search_20250305","name":"web_search"}],"weir_web_search":{}}`,
		map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 200 || searches.Load() != 1 {
		t.Fatalf("status %d searches %d: %s", r.status, searches.Load(), r.body)
	}
	if dig(r.json, "content", 1, "type") != "web_search_tool_result" || dig(r.json, "content", 1, "content", 0, "url") != "https://source.example/1" ||
		!strings.Contains(r.body, `"citations":[{"type":"web_search_result_location"`) {
		t.Errorf("anthropic answer %s", r.body)
	}

	// The search API's error answers the client.
	up.setHandler(func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Path == "/v1/tools/search" {
			writeBody(w, 503, `{"error":{"message":"search down","type":"server_error"}}`)
			return
		}
		writeBody(w, 200, `{"id":"d1","model":"ds","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"q\"}"}}]}}]}`)
	})
	r = e.post("/v1/chat/completions", searchChat)
	if r.status != 503 {
		t.Errorf("search error %d %s", r.status, r.body)
	}
}

func TestWebSearchModes(t *testing.T) {
	up := newFake(t, openAIUpstream)
	plain := newProvider("plain", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})

	// A provider that cannot search natively refuses weir's extension.
	e := searchEnv(t, plain, "")
	r := e.post("/v1/chat/completions", searchChat)
	if r.status != 400 || dig(r.json, "error", "code") != upstream.SearchNoNative || up.calls.Load() != 0 || e.rec.last(t).ErrorKind != upstream.SearchNoNative {
		t.Errorf("unsupported %d %s", r.status, r.body)
	}
	if jsonText(dig(r.json, "error", websearch.Member)) != `{"code":"web_search_unsupported","targets":[{"model":"up-model","provider":"plain","reason":"web_search_unsupported"}]}` {
		t.Errorf("unsupported detail %s", r.body)
	}
	// Each client API carries the code in its own error shape.
	r = e.do(http.MethodPost, "/v1/messages", `{"model":"web","max_tokens":10,"messages":[{"role":"user","content":"q"}],"weir_web_search":{}}`,
		map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 400 || dig(r.json, "error", "type") != "invalid_request_error" || dig(r.json, "error", "code") != upstream.SearchNoNative ||
		dig(r.json, "error", websearch.Member, "targets", 0, "provider") != "plain" {
		t.Errorf("anthropic refusal %d %s", r.status, r.body)
	}
	r = e.do(http.MethodPost, "/v1beta/models/web:generateContent", `{"contents":[{"role":"user","parts":[{"text":"q"}]}],"weir_web_search":{}}`,
		map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 400 || dig(r.json, "error", "details", 0, "reason") != upstream.SearchNoNative {
		t.Errorf("gemini refusal %d %s", r.status, r.body)
	}
	// Without the extension, the standard tool goes as loom translates it.
	r = e.post("/v1/chat/completions", `{"model":"web","messages":[{"role":"user","content":"q"}],"web_search_options":{}}`)
	if r.status != 200 || up.calls.Load() != 1 {
		t.Errorf("translated %d %s", r.status, r.body)
	}

	// reject refuses every search; off strips it, unless forced.
	plain.WebSearch = &upstream.WebSearch{Mode: upstream.WebSearchReject}
	e = searchEnv(t, plain, "")
	r = e.post("/v1/chat/completions", `{"model":"web","messages":[{"role":"user","content":"q"}],"web_search_options":{}}`)
	if r.status != 400 || dig(r.json, "error", "code") != upstream.SearchRejected || dig(r.json, "error", websearch.Member, "targets", 0, "reason") != upstream.SearchRejected {
		t.Errorf("reject %d %s", r.status, r.body)
	}
	e = searchEnv(t, plain, upstream.WebSearchOff)
	r = e.post("/v1/chat/completions", `{"model":"web","messages":[{"role":"user","content":"q"}],"web_search_options":{},"weir_web_search":{"force":false}}`)
	_, body := up.request()
	if r.status != 200 || body["web_search_options"] != nil {
		t.Errorf("off %d %s %s", r.status, r.body, jsonText(body))
	}
	r = e.post("/v1/chat/completions", searchChat)
	if r.status != 400 || dig(r.json, "error", "code") != upstream.SearchNoForce {
		t.Errorf("off and forced %d %s", r.status, r.body)
	}

	// A bad extension is the client's error.
	r = e.post("/v1/chat/completions", `{"model":"web","messages":[],"weir_web_search":{"freshness":"hour"}}`)
	if r.status != 400 || !strings.Contains(r.body, "freshness") {
		t.Errorf("bad extension %d %s", r.status, r.body)
	}

	// A stored Responses conversation needs a provider that speaks it.
	glm := newProvider("glm", "zhipu", map[string]string{"openai": up.srv.URL + "/v1"})
	e = searchEnv(t, glm, "")
	r = e.post("/v1/responses", `{"model":"web","previous_response_id":"resp_0","input":"q","tools":[{"type":"web_search"}]}`)
	if r.status != 400 || dig(r.json, "error", "code") != upstream.SearchStateful {
		t.Errorf("stateful %d %s", r.status, r.body)
	}
	// Token counting ignores the extension.
	r = e.do(http.MethodPost, "/v1/messages/count_tokens", `{"model":"web","messages":[{"role":"user","content":"q"}],"weir_web_search":{"force":true}}`,
		map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01"})
	if r.status != 200 {
		t.Errorf("count %d %s", r.status, r.body)
	}
}

func jsonText(v any) string {
	if raw, ok := v.(jsontext.Value); ok {
		return string(raw)
	}
	b, _ := json.Marshal(v, json.Deterministic(true))
	return string(b)
}

// Doubao: a Chat Completions request goes to Ark's Responses API, and
// the preset's vendor members, such as thinking, go with it.
func TestWebSearchArkKeepsThinking(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Path != "/api/v3/responses" {
			writeBody(w, 404, `{"error":{"message":"not found"}}`)
			return
		}
		writeBody(w, 200, strings.Replace(responsesReply, `"model":"up-model"`, `"model":"doubao-seed-2-0-mini-260428"`, 1))
	})
	e := searchEnv(t, newProvider("ark", "volcengine", map[string]string{"openai": up.srv.URL + "/api/v3"}), "")
	r := e.post("/v1/chat/completions", `{"model":"web","messages":[{"role":"user","content":"q"}],"thinking":{"type":"disabled"},"seed":1,"weir_web_search":{"force":true}}`)
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	_, body := up.request()
	if jsonText(body["thinking"]) != `{"type":"disabled"}` || body["seed"] != nil || jsonText(body["tools"]) != `[{"type":"web_search"}]` {
		t.Errorf("upstream body %s", jsonText(body))
	}
	if dig(r.json, websearch.Member, "model") != "doubao-seed-2-0-mini-260428" {
		t.Errorf("report model %s", jsonText(r.json[websearch.Member]))
	}
}

func TestRequireEvidence(t *testing.T) {
	up := newFake(t, zhipuUpstream)
	e := searchEnv(t, newProvider("glm", "zhipu", map[string]string{"openai": up.srv.URL + "/v1"}), "")
	body := strings.Replace(searchChat, `"force":true`, `"force":true,"raw":true,"require_evidence":true`, 1)
	r := e.post("/v1/chat/completions", body)
	if r.status != 200 || dig(r.json, websearch.Member, "sent_model") != "up-model" {
		t.Fatal(r.body)
	}
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"model":"glm","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"memory"}}]}`)
	})
	r = e.post("/v1/chat/completions", body)
	if r.status != 502 || dig(r.json, "error", "code") != upstream.SearchMissing || dig(r.json, websearch.Member, "raw", "responses", 0, "model") != "glm" {
		t.Fatal(r.body)
	}
	if r = e.post("/v1/chat/completions", searchChat); r.status != 200 {
		t.Fatal("changed legacy request", r.body)
	}
}

const kimiCall = `{"id":"k1","model":"kimi","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"ws_1","type":"builtin_function","function":{"name":"$web_search","arguments":"{}"}}]}}],"usage":{"prompt_tokens":100000,"completion_tokens":2000}}`

// The calls a loop completed are recorded and charged when a later one
// fails: the provider bills them.
func TestWebSearchLoopFailureIsCharged(t *testing.T) {
	// 100000 at $3, 2000 at $15 a million, and a search at $0.01.
	const turn = toll.Amount(340_000_000)
	for name, second := range map[string]http.HandlerFunc{
		"400":     func(w http.ResponseWriter, _ *http.Request) { writeBody(w, 400, `{"error":{"message":"org-secret"}}`) },
		"429":     func(w http.ResponseWriter, _ *http.Request) { writeBody(w, 429, `{"error":{"message":"org-secret"}}`) },
		"500":     func(w http.ResponseWriter, _ *http.Request) { writeBody(w, 500, `{"error":{"message":"org-secret"}}`) },
		"in body": func(w http.ResponseWriter, _ *http.Request) { writeBody(w, 200, `{"error":{"message":"org-secret"}}`) },
		"garbled": func(w http.ResponseWriter, _ *http.Request) { writeBody(w, 200, `{`) },
		"lost":    func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
				if strings.Contains(string(body), `"role":"tool"`) {
					second(w, r)
					return
				}
				writeBody(w, 200, kimiCall)
			})
			e := searchEnv(t, newProvider("kimi", "moonshot", map[string]string{"openai": up.srv.URL + "/v1"}), "")
			r := e.post("/v1/chat/completions", searchChat)
			rec := e.rec.last(t)
			if r.status < 400 || strings.Contains(r.body, "org-secret") {
				t.Errorf("answer %d %s", r.status, r.body)
			}
			if rec.InputTokens != 100000 || rec.OutputTokens != 2000 || rec.WebSearchCalls != 1 || rec.Cost != turn || rec.ErrorKind == "" {
				t.Errorf("record %+v", rec)
			}
			// What a broken call used is not known; a refused one used nothing.
			want := usage.CostExact
			if name == "garbled" || name == "lost" {
				want = usage.CostEstimated
			}
			if rec.CostStatus != want {
				t.Errorf("cost status %s, want %s", rec.CostStatus, want)
			}
		})
	}

	// A provider that counts nothing leaves the answer's tokens to weir.
	silent := newFake(t, func(w http.ResponseWriter, _ *http.Request, body []byte) {
		if !strings.Contains(string(body), `"role":"tool"`) {
			writeBody(w, 200, strings.Replace(kimiCall, `,"usage":{"prompt_tokens":100000,"completion_tokens":2000}`, "", 1))
			return
		}
		writeBody(w, 200, `{"id":"k2","model":"kimi","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"`+strings.Repeat("word ", 80)+`"}}]}`)
	})
	quiet := searchEnv(t, newProvider("kimi", "moonshot", map[string]string{"openai": silent.srv.URL + "/v1"}), "")
	quiet.post("/v1/chat/completions", searchChat)
	if rec := quiet.rec.last(t); rec.CostStatus != usage.CostEstimated || rec.OutputTokens != 100 || rec.InputTokens == 0 || rec.WebSearchCalls != 1 {
		t.Errorf("no usage %+v", rec)
	}

	// Another target answers after the loop broke: both are charged.
	lost := newFake(t, func(w http.ResponseWriter, _ *http.Request, body []byte) {
		if strings.Contains(string(body), `"role":"tool"`) {
			panic(http.ErrAbortHandler)
		}
		writeBody(w, 200, kimiCall)
	})
	good := newFake(t, func(w http.ResponseWriter, _ *http.Request, body []byte) {
		if !strings.Contains(string(body), `"role":"tool"`) {
			writeBody(w, 200, kimiCall)
			return
		}
		writeBody(w, 200, `{"id":"k2","model":"kimi","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`)
	})
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "moonshot", map[string]string{"openai": lost.srv.URL + "/v1"}),
		newProvider("b", "moonshot", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("web", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))})
	searchPrice(e)
	r := e.post("/v1/chat/completions", searchChat)
	if rec := e.rec.last(t); r.status != 200 || rec.Provider != "b" || rec.InputTokens != 200000 || rec.WebSearchCalls != 2 || rec.Cost != 2*turn {
		t.Errorf("failover %d %s %+v", r.status, r.body, rec)
	}
}
