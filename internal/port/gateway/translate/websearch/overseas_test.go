package websearch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/luminyra/loom"
	"github.com/luminyra/loom/gemini"
	"github.com/luminyra/loom/openai"

	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestGeminiPrepareAndDecode(t *testing.T) {
	ad, ok := Lookup(upstream.SearchGemini)
	if !ok {
		t.Fatal("gemini adapter missing")
	}
	a, body := detect(t, chatAsk, openai.Dialect)
	up, err := loom.TranslateRequest(body, openai.Dialect, gemini.Dialect, loom.Options{Model: "gemini-2.5-flash"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ad.Prepare(up, a, nil, "gemini-2.5-flash")
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatal(err)
	}
	if _, hasStream := req["stream"]; hasStream {
		t.Fatalf("gemini request must not contain stream: %s", out)
	}
	if jsonOf(req["tools"]) != `[{"google_search":{}}]` {
		t.Fatalf("gemini tools = %s", jsonOf(req["tools"]))
	}

	// Grounding supports use UTF-8 byte offsets; verify CJK byte->rune conversion.
	text := "北京是首都，上海是金融中心。"
	// "北京是首都" is 15 UTF-8 bytes (5 runes).
	raw := `{
		"modelVersion": "gemini-2.5-flash-001",
		"candidates": [{
			"finishReason": "STOP",
			"content": {"role": "model", "parts": [{"text": "` + text + `"}]},
			"groundingMetadata": {
				"webSearchQueries": ["中国首都", "上海金融"],
				"groundingChunks": [
					{"web": {"uri": "https://example.com/beijing", "title": "Beijing Guide"}},
					{"web": {"uri": "https://example.com/shanghai", "title": "Shanghai Finance"}}
				],
				"groundingSupports": [
					{"segment": {"startIndex": 0, "endIndex": 15, "text": "北京是首都"}, "groundingChunkIndices": [0]}
				]
			}
		}],
		"usageMetadata": {"promptTokenCount": 12, "candidatesTokenCount": 18}
	}`
	ans, err := ad.Decode([]byte(raw))
	if err != nil || ans.Response == nil {
		t.Fatalf("decodeGemini: %v %+v", err, ans)
	}
	rep := NewReport(upstream.SearchGemini, "gemini-2.5-flash", ans.Response)
	if rep.Searches != 2 || len(rep.Queries) != 2 || len(rep.Sources) != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(rep.Citations) != 1 || rep.Citations[0].Text != "北京是首都" || rep.Citations[0].URL != "https://example.com/beijing" {
		t.Fatalf("unexpected citations: %+v", rep.Citations)
	}
}

func TestPerplexityPrepareAndDecode(t *testing.T) {
	ad, ok := Lookup(upstream.SearchPerplexity)
	if !ok {
		t.Fatal("perplexity adapter missing")
	}
	askJSON := `{"model":"m","max_tokens":1024,"messages":[{"role":"user","content":"best CRM"}],"weir_web_search":{"force":true,"freshness":"month","context_size":"high","allowed_domains":["g2.com"],"blocked_domains":["spam.example"]}}`
	a, body := detect(t, askJSON, openai.Dialect)
	up, err := loom.TranslateRequest(body, openai.Dialect, openai.Compat, loom.Options{Model: "sonar-pro"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ad.Prepare(up, a, nil, "sonar-pro")
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatal(err)
	}
	if req["search_recency_filter"] != "month" {
		t.Fatalf("recency = %v", req["search_recency_filter"])
	}
	if jsonOf(req["search_domain_filter"]) != `["g2.com","-spam.example"]` {
		t.Fatalf("domains = %s", jsonOf(req["search_domain_filter"]))
	}

	raw := `{
		"id": "pplx-1",
		"model": "sonar-pro",
		"choices": [{"index": 0, "finish_reason": "stop", "message": {"role": "assistant", "content": "HubSpot leads SMB CRM [1], while Salesforce dominates enterprise [2]."}}],
		"citations": ["https://www.g2.com/hubspot", "https://www.g2.com/salesforce"],
		"search_results": [
			{"title": "HubSpot Reviews", "url": "https://www.g2.com/hubspot", "date": "2026-10-01"},
			{"title": "Salesforce Reviews", "url": "https://www.g2.com/salesforce", "date": "2026-10-02"}
		],
		"usage": {"prompt_tokens": 20, "completion_tokens": 30, "num_search_queries": 2}
	}`
	ans, err := ad.Decode([]byte(raw))
	if err != nil || ans.Response == nil {
		t.Fatalf("decodePerplexity: %v %+v", err, ans)
	}
	rep := NewReport(upstream.SearchPerplexity, "sonar-pro", ans.Response)
	if rep.Searches != 2 || len(rep.Sources) != 2 || len(rep.Citations) != 2 {
		t.Fatalf("unexpected perplexity report: %+v", rep)
	}
	if rep.Sources[0].Title != "HubSpot Reviews" || rep.Citations[1].URL != "https://www.g2.com/salesforce" {
		t.Fatalf("unexpected perplexity sources/citations: %+v", rep)
	}
}

func TestMistralPrepareAndDecode(t *testing.T) {
	ad, ok := Lookup(upstream.SearchMistral)
	if !ok {
		t.Fatal("mistral adapter missing")
	}
	if got := ad.URL("https://api.mistral.ai/v1", nil); got != "https://api.mistral.ai/v1/conversations" {
		t.Fatalf("mistral URL = %s", got)
	}
	a, body := detect(t, chatAsk, openai.Dialect)
	up, err := loom.TranslateRequest(body, openai.Dialect, openai.Compat, loom.Options{Model: "mistral-medium-latest"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ad.Prepare(up, a, map[string]jsontext.Value{"tool": jsontext.Value(`"web_search_premium"`)}, "mistral-medium-latest")
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatal(err)
	}
	if req["instructions"] != "Be brief." || jsonOf(req["tools"]) != `[{"type":"web_search_premium"}]` {
		t.Fatalf("mistral req = %s", out)
	}

	raw := `{
		"object": "conversation.response",
		"conversation_id": "conv_123",
		"outputs": [
			{"object": "entry", "type": "tool.execution", "id": "exec_1", "name": "web_search_premium", "arguments": "{\"query\":\"Mistral AI news\"}"},
			{"object": "entry", "type": "message.output", "id": "msg_1", "model": "mistral-medium-2508", "role": "assistant", "content": [
				{"type": "text", "text": "Mistral released Le Chat updates."},
				{"type": "tool_reference", "tool": "web_search_premium", "title": "Mistral AI", "url": "https://mistral.ai/news"}
			]}
		],
		"usage": {"prompt_tokens": 50, "completion_tokens": 25, "total_tokens": 75}
	}`
	ans, err := ad.Decode([]byte(raw))
	if err != nil || ans.Response == nil {
		t.Fatalf("decodeMistral: %v %+v", err, ans)
	}
	rep := NewReport(upstream.SearchMistral, "mistral-medium-latest", ans.Response)
	if rep.Model != "mistral-medium-2508" || rep.Searches != 1 || len(rep.Queries) != 1 || rep.Queries[0] != "Mistral AI news" {
		t.Fatalf("unexpected mistral report: %+v", rep)
	}
	if len(rep.Sources) != 1 || rep.Sources[0].URL != "https://mistral.ai/news" || len(rep.Citations) != 1 || rep.Citations[0].Text != "Mistral released Le Chat updates." {
		t.Fatalf("unexpected mistral sources/citations: %+v", rep)
	}
}
