package websearch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/luminyra/loom"
	"github.com/luminyra/loom/openai"

	"github.com/luminyra/weir/internal/domain/upstream"
)

func start(t *testing.T, adapter, ext string) *Session {
	t.Helper()
	ad, _ := Lookup(adapter)
	body := strings.Replace(chatAsk, `"force":true`, ext, 1)
	a, b := detect(t, body, openai.Dialect)
	up, err := loom.TranslateRequest(b, openai.Dialect, openai.Compat, loom.Options{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if up, err = ad.Prepare(up, a, nil, "m"); err != nil {
		t.Fatal(err)
	}
	s, err := ad.Start(up, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func toolTurn(name string, calls ...string) []byte {
	var tc []string
	for i, args := range calls {
		a, _ := json.Marshal(args)
		tc = append(tc, fmt.Sprintf(`{"id":"call_%d","type":"function","function":{"name":%q,"arguments":%s}}`, i, name, a))
	}
	return fmt.Appendf(nil, `{"id":"t","model":"m","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","reasoning_content":"preserve","tool_calls":[%s]}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		strings.Join(tc, ","))
}

const finalTurn = `{"id":"answer","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Evidence [ref_1] [ref_2]."}}],"usage":{"prompt_tokens":30,"completion_tokens":5}}`

// Kimi's builtin $web_search: weir echoes each call's arguments back as
// its result until Kimi answers, and counts each call as a search.
func TestKimiBuiltinLoop(t *testing.T) {
	s := start(t, upstream.SearchKimi, `"force":true`)
	args := `{"search_result":{"search_id":"s1"},"usage":{"total_tokens":120},"query":"真实问题"}`
	queries, ans, err := s.Turn(toolTurn("$web_search", args))
	if err != nil || ans != nil || len(queries) != 0 {
		t.Fatalf("turn: %v %v %v", queries, ans, err)
	}
	next, err := s.Next()
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []map[string]any `json:"messages"`
		Tools    []map[string]any `json:"tools"`
	}
	_ = json.Unmarshal(next, &body)
	n := len(body.Messages)
	if n != 4 || body.Messages[n-2]["reasoning_content"] != "preserve" || body.Messages[n-1]["role"] != "tool" ||
		body.Messages[n-1]["content"] != args || body.Messages[n-1]["name"] != "$web_search" || body.Messages[n-1]["tool_call_id"] != "call_0" {
		t.Fatalf("echo: %s", next)
	}
	if len(body.Tools) != 1 || body.Tools[0]["type"] != "builtin_function" {
		t.Errorf("tools %v", body.Tools)
	}
	queries, ans, err = s.Turn([]byte(`{"id":"answer","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"答案"}}],"usage":{"prompt_tokens":30,"completion_tokens":5}}`))
	if err != nil || ans == nil || ans.Err != nil || len(queries) != 0 {
		t.Fatalf("final: %v %+v %v", queries, ans, err)
	}
	r := ans.Response
	if r.Usage.WebSearches != 1 || r.Usage.Input != 40 || r.Usage.Output != 7 {
		t.Errorf("usage %+v", r.Usage)
	}
	if r.Parts[0].Kind != loom.PartWebSearch || r.Parts[0].Search.Query != "真实问题" || r.Parts[0].Search.ID != "call_0" || r.Parts[1].Text != "答案" {
		t.Errorf("parts %+v", r.Parts)
	}
	if len(s.Record.ModelResponses) != 2 || s.Record.Adapter != upstream.SearchKimi {
		t.Errorf("record %+v", s.Record)
	}
}

// DeepSeek: weir runs the searches the model asks for through its
// function, numbers the results for [ref_N], and answers calls beyond
// the budget without searching.
func TestToolSearchLoopBudget(t *testing.T) {
	s := start(t, upstream.SearchDeepSeek, `"force":true,"max_searches":3,"max_results":2`)
	queries, ans, err := s.Turn(toolTurn("web_search", `{"query":"a"}`, `{"query":"b"}`))
	if err != nil || ans != nil || len(queries) != 2 {
		t.Fatalf("turn 1: %v %v %v", queries, ans, err)
	}
	for i, q := range queries {
		u, body := s.SearchRequest("https://api.deepseek.com", q)
		if u != "https://api.deepseek.com/v1/tools/search" || string(body) != fmt.Sprintf(`{"count":2,"need_content":true,"query":%q}`, q.Text) {
			t.Errorf("search request %s %s", u, body)
		}
		if err := s.SearchResult(q, fmt.Appendf(nil, `{"results":[{"url":"https://source.example/%d","title":"T%d","snippet":"s"},{"url":"not a url"}]}`, i, i)); err != nil {
			t.Fatal(err)
		}
	}
	next, err := s.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(next), `"tool_choice":"auto"`) || !strings.Contains(string(next), `\"reference_id\":\"2\"`) {
		t.Errorf("next %s", next)
	}
	// Two calls, one search left: the second gets the budget message.
	queries, _, _ = s.Turn(toolTurn("web_search", `{"query":"c"}`, `{"query":"d"}`))
	if len(queries) != 1 {
		t.Fatalf("queries %v", queries)
	}
	if err := s.SearchResult(queries[0], []byte(`{"results":[]}`)); err != nil {
		t.Fatal(err)
	}
	next, _ = s.Next()
	if !strings.Contains(string(next), `"tool_choice":"none"`) || !strings.Contains(string(next), "search_budget_exhausted") {
		t.Errorf("budget: %s", next)
	}
	_, ans, err = s.Turn([]byte(finalTurn))
	if err != nil || ans == nil || ans.Err != nil {
		t.Fatalf("final %+v %v", ans, err)
	}
	r := ans.Response
	if r.Usage.WebSearches != 3 || len(Sources(r)) != 2 {
		t.Errorf("usage %+v sources %v", r.Usage, Sources(r))
	}
	if got := citations(r); len(got) != 2 || got[0] != (cite{"https://source.example/0", "[ref_1]"}) || got[1] != (cite{"https://source.example/1", "[ref_2]"}) {
		t.Errorf("citations %+v", got)
	}
	if len(s.Record.SearchResponses) != 3 {
		t.Errorf("record %d", len(s.Record.SearchResponses))
	}
}

func TestToolSearchLoopEdges(t *testing.T) {
	// Kimi's search API, a query too long for DeepSeek and an empty one.
	s := start(t, upstream.SearchKimiTools, `"force":true`)
	q, _, _ := s.Turn(toolTurn("web_search", `{"query":"x"}`, `{"query":""}`))
	if u, b := s.SearchRequest("https://api.moonshot.cn/v1/", q[0]); u != "https://api.moonshot.cn/v1/tools/search_pro" || string(b) != `{"limit":5,"text_query":"x","timeout_seconds":30}` {
		t.Errorf("kimi search %s %s", u, b)
	}
	if _, err := s.Next(); err == nil {
		t.Error("built a turn before its search ran")
	}
	if err := s.SearchResult(q[0], []byte(`{"error":{"message":"down"}}`)); err == nil {
		t.Error("a search API error passed")
	}
	if err := s.SearchResult(q[0], []byte(`{`)); err == nil {
		t.Error("a malformed search answer passed")
	}

	s = start(t, upstream.SearchDeepSeek, `"force":true`)
	q, _, _ = s.Turn(toolTurn("web_search", `{"query":"`+strings.Repeat("长", 129)+`"}`))
	if len(q) != 0 {
		t.Errorf("searched a query too long: %v", q)
	}
	next, _ := s.Next()
	if !strings.Contains(string(next), "exceeds 128 characters") {
		t.Errorf("next %s", next)
	}
	// A required search the model never ran fails.
	_, ans, _ := s.Turn([]byte(finalTurn))
	if ans == nil || ans.Err == nil {
		t.Errorf("answered without searching: %+v", ans)
	}

	// The client's own tool calls end the loop and go back to it.
	s = start(t, upstream.SearchDeepSeek, `"force":false`)
	_, ans, _ = s.Turn(toolTurn("lookup", `{"id":1}`))
	if ans == nil || ans.Err != nil || ans.Response.Parts[len(ans.Response.Parts)-1].Kind != loom.PartToolCall {
		t.Errorf("client tool: %+v", ans)
	}

	// A vendor error in a 200 body, a malformed answer, and a model that
	// never stops.
	s = start(t, upstream.SearchKimi, `"force":true`)
	if _, ans, _ := s.Turn([]byte(`{"error":{"code":"x","message":"bad"}}`)); ans == nil || ans.Err == nil {
		t.Error("a vendor error passed")
	}
	if _, _, err := s.Turn([]byte(`{`)); err == nil {
		t.Error("a malformed answer passed")
	}
	var err error
	for range 20 {
		if _, _, err = s.Turn(toolTurn("$web_search", `{}`)); err != nil {
			break
		}
		_, _ = s.Next()
	}
	if !errors.Is(err, ErrRounds) {
		t.Errorf("rounds: %v", err)
	}

	// A request with its own web_search function cannot take weir's.
	ad, _ := Lookup(upstream.SearchDeepSeek)
	a := &Ask{}
	if _, err := ad.Prepare([]byte(`{"messages":[],"tools":[{"type":"function","function":{"name":"web_search"}}]}`), a, nil, "m"); err == nil {
		t.Error("two web_search functions")
	}
	// Forced only when thinking is off.
	a.Search.Required = true
	out, _ := ad.Prepare([]byte(`{"messages":[],"thinking":{"type":"disabled"}}`), a, nil, "m")
	if !strings.Contains(string(out), `"tool_choice":{"function":{"name":"web_search"},"type":"function"}`) {
		t.Errorf("not forced: %s", out)
	}
	out, _ = ad.Prepare([]byte(`{"messages":[],"reasoning_effort":"none"}`), a, nil, "m")
	if !strings.Contains(string(out), `"type":"function"}`) {
		t.Errorf("not forced: %s", out)
	}
	if _, err := ad.Start([]byte(`[]`), a, nil); err == nil {
		t.Error("started on an array")
	}
	_ = jsontext.Value(nil)
}

func TestKimiEvidenceRetryBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name               string
		body               []byte
		evidence, disabled bool
	}{
		{"legacy", []byte(finalTurn), false, true},
		{"thinking", []byte(finalTurn), true, false},
		{"length", []byte(strings.Replace(finalTurn, `"stop"`, `"length"`, 1)), true, true},
		{"refusal", []byte(strings.Replace(finalTurn, `"content":`, `"refusal":"declined","content":`, 1)), true, true},
		{"empty", []byte(strings.Replace(finalTurn, `Evidence [ref_1] [ref_2].`, ` `, 1)), true, true},
		{"client tool", toolTurn("other", `{}`), true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := start(t, upstream.SearchKimiTools, `"force":true`)
			s.ask.RequireEvidence = tc.evidence
			if tc.disabled {
				s.req.set("thinking", map[string]string{"type": "disabled"})
			}
			queries, answer, err := s.Turn(tc.body)
			if err != nil || len(queries) != 0 || answer == nil || answer.Err == nil || s.retryTool {
				t.Fatalf("unexpected retry: %v %+v %v", queries, answer, err)
			}
		})
	}
}

func TestKimiEvidenceRetryUsage(t *testing.T) {
	s := start(t, upstream.SearchKimiTools, `"force":true,"require_evidence":true`)
	s.req.set("thinking", map[string]string{"type": "disabled"})
	if _, answer, err := s.Turn([]byte(finalTurn)); err != nil || answer != nil {
		t.Fatalf("first answer: %+v %v", answer, err)
	}
	next, err := s.Next()
	if err != nil || !strings.Contains(string(next), "Return a tool call only") || strings.Contains(string(next), "Evidence [ref_1]") {
		t.Fatalf("retry: %s %v", next, err)
	}
	_, answer, err := s.Turn([]byte(finalTurn))
	if err != nil || answer == nil || answer.Err == nil || answer.Response == nil || answer.Response.Usage.Input != 60 || answer.Response.Usage.Output != 10 || answer.Response.Usage.WebSearches != 0 || len(s.Record.ModelResponses) != 2 {
		t.Fatalf("second answer: %+v %v", answer, err)
	}
}
