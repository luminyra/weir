package websearch

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/luminyra/loom"
	"github.com/luminyra/loom/anthropic"
	"github.com/luminyra/loom/gemini"
	"github.com/luminyra/loom/openai"
	"github.com/luminyra/loom/responses"

	"github.com/luminyra/weir/internal/domain/upstream"
)

var update = flag.Bool("update", false, "rewrite the golden request bodies")

// chatAsk is a Chat Completions request that asks weir to search, as
// PeakGEO's measurement sends it.
const chatAsk = `{"model":"m","max_tokens":2048,"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"真实问题"}],"weir_web_search":{"force":true}}`

func detect(t *testing.T, body string, d loom.Dialect) (*Ask, []byte) {
	t.Helper()
	a, b, err := Detect([]byte(body), d)
	if err != nil || a == nil {
		t.Fatalf("Detect: %v %v", a, err)
	}
	return a, b
}

// prepared is the upstream body of an adapter for chatAsk, as the
// gateway builds it: translated to the adapter's dialect, then prepared.
func prepared(t *testing.T, adapter, model string, opts map[string]jsontext.Value) map[string]any {
	t.Helper()
	ad, ok := Lookup(adapter)
	if !ok {
		t.Fatalf("no adapter %s", adapter)
	}
	a, body := detect(t, chatAsk, openai.Dialect)
	wire := map[string]loom.Dialect{upstream.DialectOpenAI: openai.Compat, upstream.DialectResponses: responses.Dialect, upstream.DialectAnthropic: anthropic.Dialect}[ad.Wire]
	up, err := loom.TranslateRequest(body, openai.Dialect, wire, loom.Options{Model: model})
	if err != nil {
		t.Fatal(err)
	}
	out, err := ad.Prepare(up, a, opts, model)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, adapter, out)
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// golden compares a body with testdata/NAME.json.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name+".json")
	var buf bytes.Buffer
	_ = json.MarshalWrite(&buf, jsontext.Value(got), jsontext.Multiline(true), json.Deterministic(true))
	got = append(buf.Bytes(), '\n')
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run go test -update", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from its golden file:\n%s", name, got)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v, json.Deterministic(true))
	return string(b)
}

// The request of each adapter carries the vendor's search exactly as
// PeakGEO's per-vendor clients send it.
func TestPrepareMatchesPeakGEO(t *testing.T) {
	t.Run("responses", func(t *testing.T) {
		m := prepared(t, upstream.SearchResponses, "gpt-6-luna", nil)
		if jsonOf(m["tools"]) != `[{"type":"web_search"}]` || m["tool_choice"] != "required" ||
			jsonOf(m["include"]) != `["web_search_call.action.sources"]` {
			t.Errorf("tools %v choice %v include %v", m["tools"], m["tool_choice"], m["include"])
		}
	})
	t.Run("ark", func(t *testing.T) {
		m := prepared(t, upstream.SearchArk, "doubao-seed", nil)
		if jsonOf(m["tools"]) != `[{"type":"web_search"}]` || m["include"] != nil {
			t.Errorf("tools %v include %v", m["tools"], m["include"])
		}
	})
	t.Run("xai", func(t *testing.T) {
		m := prepared(t, upstream.SearchXAI, "grok-4.7", nil)
		if jsonOf(m["tools"]) != `[{"type":"web_search"}]` || m["include"] != nil {
			t.Errorf("tools %v", m["tools"])
		}
	})
	t.Run("anthropic", func(t *testing.T) {
		ad, _ := Lookup(upstream.SearchAnthropic)
		a, body := detect(t, strings.Replace(chatAsk, `"force":true`, `"force":true,"max_searches":3`, 1), openai.Dialect)
		up, err := loom.TranslateRequest(body, openai.Dialect, anthropic.Dialect, loom.Options{Model: "claude-sonnet-5"})
		if err != nil {
			t.Fatal(err)
		}
		out, err := ad.Prepare(up, a, nil, "claude-sonnet-5")
		if err != nil {
			t.Fatal(err)
		}
		golden(t, "anthropic", out)
		var m map[string]any
		_ = json.Unmarshal(out, &m)
		if jsonOf(m["tools"]) != `[{"max_uses":3,"name":"web_search","type":"web_search_20250305"}]` ||
			jsonOf(m["tool_choice"]) != `{"name":"web_search","type":"tool"}` {
			t.Errorf("tools %v choice %v", m["tools"], m["tool_choice"])
		}
		// The newest models answer a forced tool with status 400.
		if out, err = ad.Prepare(up, a, nil, "claude-sonnet-5-5"); err != nil {
			t.Fatal(err)
		}
		m = nil
		_ = json.Unmarshal(out, &m)
		if m["tool_choice"] != nil {
			t.Errorf("claude-sonnet-5-5: choice %v", m["tool_choice"])
		}
	})
	t.Run("zhipu", func(t *testing.T) {
		m := prepared(t, upstream.SearchZhipu, "glm-5.3", nil)
		want := `[{"type":"web_search","web_search":{"enable":true,"require_search":true,"search_engine":"search_pro","search_query":"真实问题","search_result":true}}]`
		if jsonOf(m["tools"]) != want || m["stream"] != false || m["tool_choice"] != nil {
			t.Errorf("tools %s", jsonOf(m["tools"]))
		}
	})
	t.Run("spark", func(t *testing.T) {
		m := prepared(t, upstream.SearchSpark, "spark-4.0", nil)
		if jsonOf(m["tools"]) != `[{"type":"web_search","web_search":{"enable":true,"search_mode":"normal","show_ref_label":true}}]` {
			t.Errorf("tools %s", jsonOf(m["tools"]))
		}
	})
	t.Run("spark-maas", func(t *testing.T) {
		m := prepared(t, upstream.SearchSpark+"-maas", "spark-x2.5", nil)
		if jsonOf(m["tools"]) != `[{"type":"web_search","web_search":{"enable":true}}]` || m["max_tokens"] != nil || m["max_completion_tokens"] != float64(2048) {
			t.Errorf("body %s", jsonOf(m))
		}
	})
	t.Run("tokenhub", func(t *testing.T) {
		m := prepared(t, upstream.SearchTokenHub, "hy3", nil)
		if jsonOf(m["web_search_options"]) != `{"enable":true,"search_source":"standard"}` || m["stream"] != false {
			t.Errorf("body %s", jsonOf(m))
		}
	})
	t.Run("qianfan", func(t *testing.T) {
		m := prepared(t, upstream.SearchQianfan, "ernie-5.1", nil)
		if m["search_source"] != "baidu_search_v2" || m["search_mode"] != "required" || m["enable_corner_markers"] != true ||
			m["enable_deep_search"] != false || m["instruction"] != "Be brief." || m["max_completion_tokens"] != float64(2048) ||
			jsonOf(m["messages"]) != `[{"content":"真实问题","role":"user"}]` || m["max_tokens"] != nil {
			t.Errorf("body %s", jsonOf(m))
		}
	})
	t.Run("dashscope", func(t *testing.T) {
		m := prepared(t, upstream.SearchDashScope, "qwen3.7-plus", map[string]jsontext.Value{"search_strategy": jsontext.Value(`"max"`)})
		params := jsonOf(m["parameters"])
		want := `{"enable_search":true,"incremental_output":true,"max_tokens":2048,"search_options":{"enable_citation":true,"enable_source":true,"forced_search":true,"search_strategy":"max"}}`
		if params != want || jsonOf(m["input"]) != `{"messages":[{"content":[{"text":"Be brief."}],"role":"system"},{"content":[{"text":"真实问题"}],"role":"user"}]}` || m["stream"] != nil {
			t.Errorf("body %s", jsonOf(m))
		}
	})
	t.Run("kimi", func(t *testing.T) {
		m := prepared(t, upstream.SearchKimi, "kimi-k3", nil)
		if jsonOf(m["tools"]) != `[{"function":{"name":"$web_search"},"type":"builtin_function"}]` {
			t.Errorf("tools %s", jsonOf(m["tools"]))
		}
	})
	t.Run("deepseek", func(t *testing.T) {
		m := prepared(t, upstream.SearchDeepSeek, "deepseek-flash", nil)
		if !strings.Contains(jsonOf(m["tools"]), `"maxLength":128`) || m["tool_choice"] != "auto" {
			t.Errorf("body %s", jsonOf(m))
		}
	})
}

func init() {
	// spark-maas is the spark adapter under another golden name.
	adapters[upstream.SearchSpark+"-maas"] = adapters[upstream.SearchSpark]
}

func TestAdapterURLs(t *testing.T) {
	for _, tc := range []struct {
		adapter, base, want string
		opts                map[string]jsontext.Value
	}{
		{upstream.SearchQianfan, "https://qianfan.baidubce.com/v2/", "https://qianfan.baidubce.com/v2/ai_search/chat/completions", nil},
		{upstream.SearchDashScope, "https://dashscope.aliyuncs.com/compatible-mode/v1", "https://dashscope.aliyuncs.com/api/v1/services/aigc/multimodal-generation/generation", nil},
		{upstream.SearchDashScope, "https://dashscope.aliyuncs.com/api/v1", "https://dashscope.aliyuncs.com/api/v1/services/aigc/text-generation/generation", map[string]jsontext.Value{"api": jsontext.Value(`"text-generation"`)}},
		{upstream.SearchDashScope, "https://relay.example", "https://relay.example/api/v1/services/aigc/multimodal-generation/generation", nil},
		{upstream.SearchArk, "https://ark.cn-beijing.volces.com/api/v3", "https://ark.cn-beijing.volces.com/api/v3/responses", nil},
		{upstream.SearchZhipu, "https://open.bigmodel.cn/api/paas/v4", "", nil},
	} {
		ad, _ := Lookup(tc.adapter)
		if got := ad.URL(tc.base, tc.opts); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.adapter, got, tc.want)
		}
	}
	if ad, _ := Lookup(upstream.SearchDashScope); ad.Header()["X-DashScope-SSE"] != "enable" || !ad.Streams(nil) {
		t.Error("DashScope needs its incremental event stream")
	}
	if ad, _ := Lookup(upstream.SearchTokenHub); ad.Streams(nil) || !ad.Streams(map[string]jsontext.Value{"stream": jsontext.Value("true")}) {
		t.Error("TokenHub streams only when its options ask")
	}
	for name, d := range upstream.SearchAdapters {
		ad, ok := Lookup(name)
		if !ok || ad.Wire != d && name != upstream.SearchArk {
			t.Errorf("adapter %s: %v", name, ad)
		}
	}
}

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    loom.Dialect
		body string
		want *loom.WebSearch
	}{
		{"none", openai.Dialect, `{"model":"m","messages":[]}`, nil},
		{"chat options", openai.Dialect, `{"model":"m","messages":[],"web_search_options":{"search_context_size":"high"}}`, &loom.WebSearch{ContextSize: "high"}},
		{"responses tool", responses.Dialect, `{"model":"m","input":"q","tools":[{"type":"web_search"}],"tool_choice":"required"}`, &loom.WebSearch{Required: true}},
		{"anthropic tool", anthropic.Dialect, `{"model":"m","max_tokens":1,"messages":[],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":2}]}`, &loom.WebSearch{MaxUses: 2}},
		{"extension", openai.Dialect, `{"model":"m","messages":[],"weir_web_search":{"force":true,"max_searches":4,"country":"CN","city":"Shanghai","allowed_domains":["a.example"]}}`,
			&loom.WebSearch{Required: true, MaxUses: 4, Location: &loom.Location{Country: "CN", City: "Shanghai"}, AllowedDomains: []string{"a.example"}}},
		{"extension null", openai.Dialect, `{"model":"m","messages":[],"weir_web_search":null}`, nil},
		{"mention only", openai.Dialect, `{"model":"m","messages":[{"role":"user","content":"what is web_search?"}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, body, err := Detect([]byte(tc.body), tc.d)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(body, []byte(Member)) {
				t.Errorf("the extension stays in %s", body)
			}
			if tc.want == nil {
				if a != nil {
					t.Fatalf("asked: %+v", a)
				}
				return
			}
			if a == nil || !reflect.DeepEqual(a.Search, *tc.want) {
				t.Fatalf("ask %+v, want %+v", a, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		d    loom.Dialect
		body string
	}{
		{openai.Dialect, `{"messages":[],"enable_search":true}`},
		{openai.Dialect, `{"messages":[],"tools":[{"type":"builtin_function","function":{"name":"$web_search"}}]}`},
		{gemini.Dialect, `{"contents":[],"tools":[{"google_search_retrieval":{}}]}`},
	} {
		if a, _, err := Detect([]byte(tc.body), tc.d); err != nil || a == nil || !a.Vendor {
			t.Errorf("%s: %+v %v, want a vendor's search", tc.body, a, err)
		}
	}
	stateful := `{"model":"m","previous_response_id":"resp_1","input":"q","tools":[{"type":"web_search"}]}`
	if a, _, err := Detect([]byte(stateful), responses.Dialect); err != nil || a == nil || !a.Stateful {
		t.Errorf("stateful search: %+v %v", a, err)
	}
	for _, bad := range []string{`{"weir_web_search":{"max_results":99}}`, `{"weir_web_search":{"freshness":"hour"}}`, `{"weir_web_search":{"context_size":"x"}}`, `{"weir_web_search":{"max_searches":-1}}`, `{"weir_web_search":"yes"}`} {
		if _, _, err := Detect([]byte(bad), openai.Dialect); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if a, _, err := Detect([]byte(`{"weir_web_search":{"raw":true},"messages":"not a list"}`), openai.Dialect); err != nil || a == nil || !a.Raw {
		t.Errorf("an extension on a body loom cannot read: %+v %v", a, err)
	}
}

func TestStrip(t *testing.T) {
	for _, tc := range []struct{ wire, in, want string }{
		{"openai", `{"messages":[],"web_search_options":{}}`, `{"messages":[]}`},
		{"responses", `{"input":"q","tools":[{"type":"web_search"}],"tool_choice":"required","max_tool_calls":2}`, `{"input":"q"}`},
		{"responses", `{"tools":[{"type":"function","name":"f"},{"type":"web_search_preview"}],"tool_choice":{"type":"web_search_preview"}}`, `{"tools":[{"type":"function","name":"f"}]}`},
		{"anthropic", `{"tools":[{"type":"web_search_20250305","name":"web_search"},{"name":"f"}],"tool_choice":{"type":"tool","name":"web_search"}}`, `{"tools":[{"name":"f"}]}`},
		{"gemini", `{"tools":[{"google_search":{}},{"functionDeclarations":[]}]}`, `{"tools":[{"functionDeclarations":[]}]}`},
		{"gemini", `{"tools":[{"googleSearch":{}}]}`, `{}`},
		{"gemini", `{"tools":[{"google_search":{},"codeExecution":{}},{"enterpriseWebSearch":{}}]}`, `{"tools":[{"codeExecution":{}}]}`},
		{"openai", `{"messages":[],"enable_search":true,"search_parameters":{"mode":"on"},"force_search_enhancement":true}`, `{"messages":[]}`},
		{"openai", `{"tools":[{"type":"web_search","web_search":{}},{"type":"function","function":{"name":"f"}}],"tool_choice":"auto"}`, `{"tool_choice":"auto","tools":[{"type":"function","function":{"name":"f"}}]}`},
		{"gemini", `{"tools":{"google_search":{},"codeExecution":{}}}`, `{"tools":[{"codeExecution":{}}]}`},
		{"responses", `{"input":[{"type":"additional_tools","tools":[{"type":"web_search"}]},{"role":"user","content":"q"}]}`, `{"input":[{"role":"user","content":"q"}]}`},
		{"responses", `{"input":[{"type":"tool_search_output","tools":[{"type":"web_search"},{"type":"function","name":"f"}]}]}`, `{"input":[{"type":"tool_search_output","tools":[{"type":"function","name":"f"}]}]}`},
		{"responses", `{"tools":[{"type":"namespace","name":"n","tools":[{"type":"web_search"},{"type":"function","name":"f"}]}],"tool_choice":{"type":"web_search"}}`, `{"tools":[{"type":"namespace","name":"n","tools":[{"type":"function","name":"f"}]}]}`},
		{"responses", `{"tools":[{"type":"namespace","name":"n","tools":[{"type":"web_search"}]}],"tool_choice":"required"}`, `{}`},
	} {
		got, err := Strip([]byte(tc.in), tc.wire)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s %s: %s %v, want %s", tc.wire, tc.in, got, err, tc.want)
		}
	}
	if _, err := Strip([]byte(`[]`), "openai"); err == nil {
		t.Error("stripped an array")
	}
}

// PeakGEO's recorded vendor answers.
const (
	zhipuFixture     = `{"id":"glm-answer","request_id":"glm-request","model":"glm-4-air","choices":[{"finish_reason":"stop","message":{"content":"  参考资料[ref_7]，不要错连[1]。https://invented.example  ","reasoning_content":"private thought"}}],"web_search":[{"refer":"ref_7","title":"官方资料","link":"https://source.example"}],"usage":{"prompt_tokens":12,"completion_tokens":8}}`
	sparkFixture     = `{"code":0,"message":"Success","sid":"spark-answer","choices":[{"message":{"role":"assistant","content":"  参考资料[7]。  ","plugins_content":[{"name":"ifly_search","content":"[{\"index\":7,\"title\":\"官方资料\",\"url\":\"https://source.example\"}]"}]},"index":0,"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8}}`
	tokenHubFixture  = `{"id":"answer","model":"model","choices":[{"finish_reason":"stop","message":{"content":"小规模实验[2][3]。","search_results":[{"index":3,"url":"https://example.com/three","name":"来源三"},{"index":2,"url":"https://example.com/two","name":"来源二"}]}}]}`
	tokenHubStream   = "data: {\"id\":\"answer\",\"model\":\"model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"search_results\":[{\"index\":3,\"url\":\"https://example.com/three\",\"name\":\"来源三\"},{\"index\":2,\"url\":\"https://example.com/two\",\"name\":\"来源二\"}]}}]}\n\n" + "data: {\"id\":\"answer\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"小规模实验[2\"}}]}\n\n" + "data: {\"id\":\"answer\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"][3]。\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	qianfanFixture   = `{"request_id":"wenxin-citation","model":"ernie-5.1","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"来源^[7][12]^及^[7]^。"}}],"references":[{"id":7,"url":"https://source.example/seven","title":"七"},{"id":12,"url":"https://source.example/twelve"}],"usage":{"prompt_tokens":5,"completion_tokens":6}}`
	dashScopeFixture = "id:1\nevent:result\ndata:{\"request_id\":\"qwen-answer\",\"output\":{\"choices\":[],\"search_info\":{\"search_results\":[{\"index\":7,\"title\":\"官方资料\",\"url\":\"https://source.example\"}]}}}\n\n" +
		"id:2\nevent:result\ndata:{\"request_id\":\"qwen-answer\",\"output\":{\"choices\":[{\"message\":{\"content\":[{\"text\":\"  官方\"}]},\"finish_reason\":\"null\"}]}}\n\n" +
		"id:3\nevent:result\ndata:{\"request_id\":\"qwen-answer\",\"output\":{\"choices\":[{\"message\":{\"content\":[{\"text\":\"资料[7]。  \"}]},\"finish_reason\":\"stop\"}]},\"usage\":{\"input_tokens\":12,\"output_tokens\":8,\"plugins\":{\"search\":{\"count\":1,\"strategy\":\"max\"}}}}\n\n"
)

type cite struct {
	url  string
	text string
}

// citations lists the citations of an answer's text with the text they
// cite.
func citations(r *loom.Response) []cite {
	var out []cite
	for _, p := range r.Parts {
		if p.Kind != loom.PartText {
			continue
		}
		runes := []rune(p.Text)
		for _, c := range p.Citations {
			out = append(out, cite{c.URL, string(runes[c.Start:c.End])})
		}
	}
	return out
}

func decode(t *testing.T, adapter, raw string) *loom.Response {
	t.Helper()
	ad, _ := Lookup(adapter)
	ans, err := ad.Decode([]byte(raw))
	if err != nil || ans.Err != nil {
		t.Fatalf("%s: %v %v", adapter, err, ans)
	}
	return ans.Response
}

func TestDecodeVendorAnswers(t *testing.T) {
	for _, tc := range []struct {
		adapter, raw, text string
		sources            []string
		cites              []cite
		searches           int64
	}{
		{upstream.SearchZhipu, zhipuFixture, "  参考资料[ref_7]，不要错连[1]。https://invented.example  ", []string{"https://source.example"},
			[]cite{{"https://source.example", "[ref_7]"}}, 1},
		{upstream.SearchSpark, sparkFixture, "  参考资料[7]。  ", []string{"https://source.example"}, []cite{{"https://source.example", "[7]"}}, 1},
		{upstream.SearchTokenHub, tokenHubFixture, "小规模实验[2][3]。", []string{"https://example.com/three", "https://example.com/two"},
			[]cite{{"https://example.com/two", "[2]"}, {"https://example.com/three", "[3]"}}, 1},
		{upstream.SearchTokenHub, tokenHubStream, "小规模实验[2][3]。", []string{"https://example.com/three", "https://example.com/two"},
			[]cite{{"https://example.com/two", "[2]"}, {"https://example.com/three", "[3]"}}, 1},
		{upstream.SearchQianfan, qianfanFixture, "来源^[7][12]^及^[7]^。", []string{"https://source.example/seven", "https://source.example/twelve"},
			[]cite{{"https://source.example/seven", "^[7][12]^"}, {"https://source.example/twelve", "^[7][12]^"}, {"https://source.example/seven", "^[7]^"}}, 1},
		{upstream.SearchDashScope, dashScopeFixture, "  官方资料[7]。  ", []string{"https://source.example"}, []cite{{"https://source.example", "[7]"}}, 1},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			r := decode(t, tc.adapter, tc.raw)
			var text string
			for _, p := range r.Parts {
				if p.Kind == loom.PartText {
					text += p.Text
				}
			}
			if text != tc.text {
				t.Errorf("text %q", text)
			}
			var urls []string
			for _, s := range Sources(r) {
				urls = append(urls, s.URL)
			}
			if !reflect.DeepEqual(urls, tc.sources) {
				t.Errorf("sources %v", urls)
			}
			if got := citations(r); !reflect.DeepEqual(got, tc.cites) {
				t.Errorf("citations %+v", got)
			}
			if r.Usage.WebSearches != tc.searches {
				t.Errorf("searches %d", r.Usage.WebSearches)
			}
			for _, p := range r.Parts {
				if p.Kind == loom.PartText {
					t.Error("the answer comes before its search")
				}
				if p.Kind == loom.PartWebSearch {
					break
				}
			}
		})
	}
	if r := decode(t, upstream.SearchDashScope, dashScopeFixture); r.Usage.Input != 12 || r.Usage.Output != 8 || r.ID != "qwen-answer" || r.Stop != loom.StopEnd {
		t.Errorf("DashScope answer %+v", r)
	}
	if r := decode(t, upstream.SearchSpark, sparkFixture); r.ID != "spark-answer" {
		t.Errorf("Spark's sid is its ID: %q", r.ID)
	}
	// An answer that did not search is no search, and binds nothing.
	r := decode(t, upstream.SearchSpark, `{"id":"maas-answer","model":"spark-x2.5","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"官方文档 [1]"}}]}`)
	if r.Usage.WebSearches != 0 || len(Sources(r)) != 0 || len(citations(r)) != 0 {
		t.Errorf("invented a search: %+v", r)
	}
	// A number binds only to a source that names it, never by position.
	r = decode(t, upstream.SearchTokenHub, `{"choices":[{"finish_reason":"stop","message":{"content":"小规模实验[1][2][07]。","search_results":[{"url":"https://example.com/one"},{"index":9,"url":"https://example.com/nine"},{"index":"7","url":"https://example.com/seven"},{"index":2,"url":"ftp://bad.example"}]}}]}`)
	if len(citations(r)) != 0 || len(Sources(r)) != 3 {
		t.Errorf("bound by position: %+v %v", citations(r), Sources(r))
	}
	if r := decode(t, upstream.SearchQianfan, `{"is_safe":false,"choices":[{"finish_reason":"stop","message":{"content":"x"}}]}`); r.Stop != loom.StopContentFilter {
		t.Errorf("an unsafe query is filtered: %v", r.Stop)
	}
}

func TestDecodeVendorErrors(t *testing.T) {
	for _, tc := range []struct {
		adapter, raw string
		kind         loom.ErrorKind
	}{
		{upstream.SearchSpark, `{"code":11203,"message":"limit"}`, loom.ErrorRateLimit},
		{upstream.SearchSpark, `{"code":11200,"message":"not authorized"}`, loom.ErrorPermission},
		{upstream.SearchZhipu, `{"error":{"code":"1113","message":"balance"}}`, loom.ErrorPermission},
		{upstream.SearchZhipu, `{"error":{"code":"1003","message":"expired"}}`, loom.ErrorAuthentication},
		{upstream.SearchZhipu, `{"error":{"code":"new","message":"failed"}}`, loom.ErrorInvalidRequest},
		{upstream.SearchQianfan, `{"code":"336003","message":"bad"}`, loom.ErrorInvalidRequest},
		{upstream.SearchTokenHub, `{"error":{"code":"x","message":"bad"}}`, loom.ErrorInvalidRequest},
		{upstream.SearchDashScope, dashScopeFixture + "event:error\ndata:{\"code\":\"insufficient_quota\",\"message\":\"billing\"}\n\n", loom.ErrorRateLimit},
		{upstream.SearchDashScope, `{"code":"InvalidApiKey","message":"no"}`, loom.ErrorAuthentication},
	} {
		ad, _ := Lookup(tc.adapter)
		ans, err := ad.Decode([]byte(tc.raw))
		if err != nil || ans.Err == nil || ans.Err.Kind != tc.kind {
			t.Errorf("%s %s: %+v %v", tc.adapter, tc.raw, ans, err)
		}
	}
	for _, tc := range []struct{ adapter, raw string }{
		{upstream.SearchZhipu, `{`},
		{upstream.SearchSpark, strings.Replace(sparkFixture, `[{\"index\":7`, `[{invalid`, 1)},
		{upstream.SearchDashScope, strings.ReplaceAll(dashScopeFixture, `"stop"`, `"null"`)},
		{upstream.SearchDashScope, dashScopeFixture + "data:{invalid}\n"},
		{upstream.SearchTokenHub, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"},
		{upstream.SearchQianfan, `[]`},
	} {
		ad, _ := Lookup(tc.adapter)
		if ans, err := ad.Decode([]byte(tc.raw)); err == nil && ans.Err == nil {
			t.Errorf("%s accepted %q", tc.adapter, tc.raw)
		}
	}
	r := decode(t, upstream.SearchDashScope, strings.Replace(dashScopeFixture, `"stop"`, `"length"`, 1))
	if r.Stop != loom.StopMaxTokens {
		t.Errorf("a truncated answer is not cut short: %v", r.Stop)
	}
}

func TestReport(t *testing.T) {
	r := decode(t, upstream.SearchQianfan, qianfanFixture)
	r.Parts = append([]loom.Part{{Kind: loom.PartWebSearch, Search: &loom.Search{Query: "问题"}}}, r.Parts...)
	r.Parts = append(r.Parts, loom.Part{Kind: loom.PartText, Text: "再[7]", Citations: []loom.Citation{{URL: "https://source.example/seven", Start: 1, End: 4}, {URL: "https://unbound.example"}}})
	rep := NewReport(upstream.SearchQianfan, "sent-model", r)
	if rep.Model != "ernie-5.1" {
		t.Errorf("the vendor's model is not reported: %q", rep.Model)
	}
	// DashScope's native answer names no model: the one sent stands.
	if d := NewReport(upstream.SearchDashScope, "qwen3.7-plus", decode(t, upstream.SearchDashScope, dashScopeFixture)); d.Model != "qwen3.7-plus" {
		t.Errorf("dashscope model %q", d.Model)
	}
	// A cited URL no search listed is a source too, after the listed ones.
	if rep.Searches != 1 || len(rep.Sources) != 3 || rep.Sources[0].Title != "七" || rep.Sources[2].URL != "https://unbound.example" || !reflect.DeepEqual(rep.Queries, []string{"问题"}) {
		t.Errorf("report %+v", rep)
	}
	last := rep.Citations[len(rep.Citations)-2]
	if last.Start == nil || *last.Start != 19 || *last.End != 22 || last.Text != "[7]" {
		t.Errorf("an offset is not counted over the joined text: %+v", last)
	}
	if u := rep.Citations[len(rep.Citations)-1]; u.Start != nil || u.URL != "https://unbound.example" {
		t.Errorf("unbound %+v", u)
	}
	rep.AddRaw([]byte(qianfanFixture))
	rep.AddRaw([]byte(dashScopeFixture))
	if len(rep.Raw.Responses) != 4 || rep.Raw.Truncated {
		t.Errorf("raw %d %v", len(rep.Raw.Responses), rep.Raw.Truncated)
	}
	rep.AddRecord(Record{ModelResponses: []jsontext.Value{jsontext.Value(`{"a":1}`)}, SearchResponses: []jsontext.Value{jsontext.Value(`{"b":2}`)}})
	if len(rep.Raw.Searches) != 1 {
		t.Error("search answers lost")
	}
	rep.AddRaw(bytes.Repeat([]byte(`"`+strings.Repeat("x", 1<<20)+`"`), 1)[:0])
	big := []byte(`"` + strings.Repeat("x", maxRaw) + `"`)
	rep.AddRaw(big)
	rep.AddRecord(Record{SearchResponses: []jsontext.Value{big}})
	if !rep.Raw.Truncated {
		t.Error("an oversized payload is kept")
	}

	body := Inject([]byte(`{"id":"x","choices":[]}`), &Report{Searches: 2, Sources: []ReportSource{}, Citations: []ReportCitation{}})
	if string(body) != `{"id":"x","choices":[],"weir_web_search":{"searches":2,"sources":[],"citations":[]}}` {
		t.Errorf("inject %s", body)
	}
	if got := Inject([]byte(`[1]`), rep); string(got) != `[1]` {
		t.Errorf("injected into %s", got)
	}
	if !bytes.HasPrefix(Event(&Report{}), []byte("event: weir_web_search\ndata: {")) {
		t.Errorf("event %s", Event(&Report{}))
	}
}

type flushRecorder struct {
	bytes.Buffer
	flushed int
}

func (f *flushRecorder) Flush() { f.flushed++ }

func TestHoldDoneAndTee(t *testing.T) {
	var w flushRecorder
	h := &HoldDone{W: &w}
	_, _ = h.Write([]byte("data: {\"a\":1}\n\n"))
	_, _ = h.Write([]byte("data: {\"b\":2}\n\ndata: [DONE]\n\n"))
	h.Flush()
	if err := h.Close(&Report{Sources: []ReportSource{}, Citations: []ReportCitation{}}); err != nil {
		t.Fatal(err)
	}
	want := "data: {\"a\":1}\n\ndata: {\"b\":2}\n\nevent: weir_web_search\ndata: {\"searches\":0,\"sources\":[],\"citations\":[]}\n\ndata: [DONE]\n\n"
	if w.String() != want || w.flushed < 2 {
		t.Errorf("stream %q flushed %d", w.String(), w.flushed)
	}
	var plain bytes.Buffer
	h = &HoldDone{W: &plain}
	_, _ = h.Write([]byte("event: message_stop\ndata: {}\n\n"))
	_ = h.Close(nil)
	if plain.String() != "event: message_stop\ndata: {}\n\n" {
		t.Errorf("stream %q", plain.String())
	}
	tee := &Tee{R: strings.NewReader("abc")}
	b := make([]byte, 2)
	for {
		if _, err := tee.Read(b); err != nil {
			break
		}
	}
	if tee.Buf.String() != "abc" {
		t.Errorf("tee %q", tee.Buf.String())
	}
}
