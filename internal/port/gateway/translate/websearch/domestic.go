package websearch

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/luminyra/loom"
	"github.com/luminyra/loom/openai"

	"github.com/luminyra/weir/internal/domain/upstream"
)

func init() {
	register(&Adapter{Name: upstream.SearchZhipu, Wire: upstream.DialectOpenAI, Kind: Buffered, prepare: zhipuTool, decode: decodeZhipu})
	register(&Adapter{Name: upstream.SearchSpark, Wire: upstream.DialectOpenAI, Kind: Buffered, prepare: sparkTool, decode: decodeSpark})
	register(&Adapter{Name: upstream.SearchTokenHub, Wire: upstream.DialectOpenAI, Kind: Buffered, prepare: tokenHubOptions, decode: decodeTokenHub, streamOption: true})
	register(&Adapter{Name: upstream.SearchQianfan, Wire: upstream.DialectOpenAI, Kind: Buffered, prepare: qianfanSearch, decode: decodeQianfan,
		url: func(base string, _ map[string]jsontext.Value) string { return base + "/ai_search/chat/completions" }})
	register(&Adapter{Name: upstream.SearchDashScope, Wire: upstream.DialectOpenAI, Kind: Buffered, Stream: true, prepare: dashScopeNative, decode: decodeDashScope,
		url: dashScopeURL, header: map[string]string{"X-DashScope-SSE": "enable"}})
}

// lastUserText returns the text of the latest user message of a Chat
// Completions body.
func lastUserText(o object) string {
	var msgs []struct {
		Role    string         `json:"role"`
		Content jsontext.Value `json:"content"`
	}
	_ = o.get("messages", &msgs)
	for _, msg := range slices.Backward(msgs) {
		if msg.Role == "user" {
			return contentText(msg.Content)
		}
	}
	return ""
}

// contentText joins the text of a Chat Completions content.
func contentText(c jsontext.Value) string {
	var s string
	if json.Unmarshal(c, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(c, &parts)
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// zhipuFreshness maps a freshness to Zhipu's search_recency_filter.
var zhipuFreshness = map[string]string{"day": "oneDay", "week": "oneWeek", "month": "oneMonth", "year": "oneYear"}

// zhipuTool adds Zhipu's web_search tool, asking for its sources, as
// PeakGEO's zhipu protocol does: search_pro, the latest user message as
// the query, and require_search when the request requires a search.
func zhipuTool(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
	ws := map[string]any{"enable": true, "search_engine": "search_pro", "search_result": true, "search_query": lastUserText(o)}
	if a.Search.Required {
		ws["require_search"] = true
	}
	if a.Strategy != "" {
		ws["search_engine"] = a.Strategy
	}
	if a.MaxResults > 0 {
		ws["count"] = a.MaxResults
	}
	if f := zhipuFreshness[a.Freshness]; f != "" {
		ws["search_recency_filter"] = f
	}
	if len(a.Search.AllowedDomains) > 0 {
		ws["search_domain_filter"] = a.Search.AllowedDomains[0]
	}
	merge(ws, opts)
	addChatTool(o, map[string]any{"type": "web_search", "web_search": ws})
	return nil
}

// addChatTool puts a vendor's search tool among a Chat Completions
// body's tools, replacing the standard web_search_options.
func addChatTool(o object, tool map[string]any) {
	delete(o, "web_search_options")
	var tools []jsontext.Value
	_ = o.get("tools", &tools)
	tools = slicesDeleteSearch(tools)
	b, _ := json.Marshal(tool, json.Deterministic(true))
	o.set("tools", append(tools, b))
}

// slicesDeleteSearch drops web_search tools a client sent in a vendor's
// own form, which the adapter's replaces.
func slicesDeleteSearch(tools []jsontext.Value) []jsontext.Value {
	out := tools[:0]
	for _, t := range tools {
		var v struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(t, &v) == nil && v.Type == "web_search" {
			continue
		}
		out = append(out, t)
	}
	return out
}

// sparkMaaS reports Spark X2.5 on the Xingchen MaaS API, whose search
// tool takes no options and which refuses the older sampling members.
func sparkMaaS(model string) bool { return strings.HasPrefix(model, "spark-x2.5") }

// sparkTool adds Spark's web_search tool with reference labels, as
// PeakGEO's spark protocol does.
func sparkTool(o object, a *Ask, opts map[string]jsontext.Value, model string) error {
	ws := map[string]any{"enable": true}
	if sparkMaaS(model) {
		if o.has("max_tokens") && !o.has("max_completion_tokens") {
			o["max_completion_tokens"] = o["max_tokens"]
		}
		for _, k := range []string{"max_tokens", "temperature", "top_p", "show_ref_label", "search_mode", "enable_thinking"} {
			delete(o, k)
		}
	} else {
		ws["show_ref_label"], ws["search_mode"] = true, "normal"
		if a.Strategy != "" {
			ws["search_mode"] = a.Strategy
		}
	}
	merge(ws, opts)
	delete(o, "tool_choice")
	addChatTool(o, map[string]any{"type": "web_search", "web_search": ws})
	return nil
}

// tokenHubOptions sets TokenHub's web_search_options, which replace the
// standard ones.
func tokenHubOptions(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
	ws := map[string]any{"enable": true, "search_source": "standard"}
	if a.Strategy != "" {
		ws["search_source"] = a.Strategy
	}
	merge(ws, opts)
	delete(ws, "stream")
	o.set("web_search_options", ws)
	return nil
}

// qianfanFreshness maps a freshness to Qianfan's search_recency_filter,
// whose shortest is a week.
var qianfanFreshness = map[string]string{"day": "week", "week": "week", "month": "month", "year": "year"}

// qianfanSearch turns a Chat Completions body into Baidu's AI search
// request, as PeakGEO's wenxin protocol does: the system prompt as
// instruction, search_mode required when the request requires a search,
// and corner markers to bind citations.
func qianfanSearch(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
	var msgs []map[string]jsontext.Value
	_ = o.get("messages", &msgs)
	var system []string
	kept := msgs[:0]
	for _, m := range msgs {
		var role string
		_ = json.Unmarshal(m["role"], &role)
		if role == "system" || role == "developer" {
			system = append(system, contentText(m["content"]))
			continue
		}
		kept = append(kept, m)
	}
	o.set("messages", kept)
	if len(system) > 0 && !o.has("instruction") {
		o.set("instruction", strings.Join(system, "\n\n"))
	}
	if o.has("max_tokens") && !o.has("max_completion_tokens") {
		o["max_completion_tokens"] = o["max_tokens"]
	}
	delete(o, "max_tokens")
	delete(o, "web_search_options")
	o.set("search_source", "baidu_search_v2")
	o.set("enable_deep_search", false)
	o.set("search_mode", "auto")
	if a.Search.Required {
		o.set("search_mode", "required")
	}
	o.set("enable_corner_markers", true)
	if a.MaxResults > 0 {
		o.set("resource_type_filter", []map[string]any{{"type": "web", "top_k": a.MaxResults}})
	}
	if f := qianfanFreshness[a.Freshness]; f != "" {
		o.set("search_recency_filter", f)
	}
	if len(a.Search.AllowedDomains) > 0 {
		o.set("search_domain_filter", a.Search.AllowedDomains)
	}
	maps.Copy(o, opts)
	return nil
}

// dashScopeAPI names the native DashScope generation API a provider's
// options choose: multimodal-generation, which Qwen 3.5 and later need
// to search, or text-generation.
func dashScopeAPI(opts map[string]jsontext.Value) string {
	var api string
	if v, ok := opts["api"]; ok && json.Unmarshal(v, &api) == nil && api == "text-generation" {
		return api
	}
	return "multimodal-generation"
}

// dashScopeURL is the native generation URL of a DashScope endpoint,
// which returns the sources that the compatible mode leaves out.
func dashScopeURL(base string, opts map[string]jsontext.Value) string {
	path := "/api/v1/services/aigc/" + dashScopeAPI(opts) + "/generation"
	if before, _, ok := strings.Cut(base, "/compatible-mode/"); ok {
		return before + path
	}
	if before, _, ok := strings.Cut(base, "/api/v1"); ok {
		return before + path
	}
	return base + path
}

// dashScopeNative turns a Chat Completions body into DashScope's native
// generation request, as PeakGEO's dashscope_multimodal protocol does:
// the messages in input, every other member in parameters with
// incremental output, and enable_search with its sources and citations.
func dashScopeNative(o object, a *Ask, opts map[string]jsontext.Value, model string) error {
	api := dashScopeAPI(opts)
	var msgs []map[string]jsontext.Value
	_ = o.get("messages", &msgs)
	for _, m := range msgs {
		c, ok := m["content"]
		if !ok || c.Kind() == 'n' {
			continue
		}
		if api == "text-generation" {
			if c.Kind() == '[' {
				b, _ := json.Marshal(contentText(c))
				m["content"] = b
			}
			continue
		}
		var blocks []map[string]string
		var s string
		if json.Unmarshal(c, &s) == nil {
			blocks = []map[string]string{{"text": s}}
		} else {
			var parts []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			_ = json.Unmarshal(c, &parts)
			for _, p := range parts {
				switch p.Type {
				case "text":
					blocks = append(blocks, map[string]string{"text": p.Text})
				case "image_url":
					blocks = append(blocks, map[string]string{"image": p.ImageURL.URL})
				}
			}
		}
		b, _ := json.Marshal(blocks)
		m["content"] = b
	}
	params := map[string]jsontext.Value{}
	for k, v := range o {
		switch k {
		case "model", "messages", "stream", "stream_options", "web_search_options", "reasoning_effort":
		default:
			params[k] = v
		}
		delete(o, k)
	}
	set := func(k string, v any) { params[k], _ = json.Marshal(v, json.Deterministic(true)) }
	set("incremental_output", true)
	if api == "text-generation" {
		set("result_format", "message")
	}
	set("enable_search", true)
	so := map[string]any{"enable_source": true, "enable_citation": true}
	if a.Search.Required {
		so["forced_search"] = true
	}
	if a.Strategy != "" {
		so["search_strategy"] = a.Strategy
	}
	for k, v := range opts {
		if k != "api" {
			so[k] = v
		}
	}
	set("search_options", so)
	o.set("model", model)
	o.set("input", map[string]any{"messages": msgs})
	o.set("parameters", params)
	return nil
}

// chatAnswer reads an OpenAI-compatible answer with loom.
func chatAnswer(raw []byte) (*loom.Response, error) {
	return openai.Compat.DecodeResponse(raw)
}

// envelope is the error envelope domestic vendors put in an answer of
// HTTP status 200.
type envelope struct {
	Code    jsontext.Value `json:"code"`
	Message string         `json:"message"`
	Error   *struct {
		Code    jsontext.Value `json:"code"`
		Message string         `json:"message"`
	} `json:"error"`
}

// failure reads a vendor's error from an answer, with kinds of the codes
// that are not invalid requests.
func (e envelope) failure(vendor string, kinds map[string]loom.ErrorKind) *loom.Error {
	code, msg := e.Code, e.Message
	if e.Error != nil {
		code, msg = e.Error.Code, e.Error.Message
	}
	c := strings.Trim(string(code), `"`)
	if e.Error == nil && (c == "" || c == "0" || c == "null" || strings.EqualFold(c, "success")) {
		return nil
	}
	kind, ok := kinds[c]
	if !ok {
		kind = loom.ErrorInvalidRequest
	}
	return &loom.Error{Kind: kind, Status: loom.StatusOf(kind), Type: c, Message: fmt.Sprintf("%s: %s: %s", vendor, c, msg)}
}

// The business codes of Zhipu and Spark, as PeakGEO classifies them.
var (
	zhipuCodes = map[string]loom.ErrorKind{
		"1000": loom.ErrorAuthentication, "1001": loom.ErrorAuthentication, "1003": loom.ErrorAuthentication,
		"1005": loom.ErrorAuthentication, "1220": loom.ErrorAuthentication,
		"1113": loom.ErrorPermission, "1308": loom.ErrorPermission, "1309": loom.ErrorPermission, "1310": loom.ErrorPermission,
		"1316": loom.ErrorPermission, "1317": loom.ErrorPermission, "1318": loom.ErrorPermission, "1319": loom.ErrorPermission,
		"1320": loom.ErrorPermission, "1321": loom.ErrorPermission,
		"1302": loom.ErrorRateLimit, "1305": loom.ErrorRateLimit, "1313": loom.ErrorRateLimit,
		"1311": loom.ErrorPermission, "1314": loom.ErrorPermission, "1315": loom.ErrorPermission,
		"1200": loom.ErrorServer, "1230": loom.ErrorServer, "1234": loom.ErrorServer,
	}
	sparkCodes = map[string]loom.ErrorKind{
		"10007": loom.ErrorRateLimit, "11201": loom.ErrorRateLimit, "11202": loom.ErrorRateLimit, "11203": loom.ErrorRateLimit,
		"11200": loom.ErrorPermission,
	}
)

// decodeZhipu reads Zhipu's answer: its sources in web_search, each with
// the refer (ref_7) that the answer cites as [ref_7] or [7].
func decodeZhipu(raw []byte) (*Answer, error) {
	var v struct {
		envelope
		Sources []map[string]any `json:"web_search"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, loom.Malformed(err)
	}
	if e := v.failure("zhipu", zhipuCodes); e != nil {
		return &Answer{Err: e}, nil
	}
	r, err := chatAnswer(raw)
	if err != nil {
		return nil, err
	}
	var srcs []source
	for _, m := range v.Sources {
		s, ok := readSource(m)
		if !ok {
			continue
		}
		id := ""
		if refer, ok := m["refer"].(string); ok {
			if n, ok := strings.CutPrefix(strings.TrimSpace(refer), "ref_"); ok {
				id = n
			}
		}
		srcs = append(srcs, source{s, id})
	}
	var searches []loom.Part
	if v.Sources != nil {
		searches = []loom.Part{searchPart("", "", srcs)}
		r.Usage.WebSearches = 1
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}

// decodeSpark reads Spark's answer: its sources in the content of the
// ifly_search plugin, a JSON string, each with the index the answer
// cites.
func decodeSpark(raw []byte) (*Answer, error) {
	var v struct {
		envelope
		SID     string `json:"sid"`
		Choices []struct {
			Message struct {
				Plugins []struct {
					Name    string `json:"name"`
					Content string `json:"content"`
				} `json:"plugins_content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, loom.Malformed(err)
	}
	if e := v.failure("spark", sparkCodes); e != nil {
		return &Answer{Err: e}, nil
	}
	r, err := chatAnswer(raw)
	if err != nil {
		return nil, err
	}
	if r.ID == "" {
		r.ID = v.SID
	}
	var srcs []source
	searched := false
	if len(v.Choices) > 0 {
		for _, p := range v.Choices[0].Message.Plugins {
			if p.Name != "ifly_search" {
				continue
			}
			searched = true
			var list []map[string]any
			if err := json.Unmarshal([]byte(p.Content), &list); err != nil {
				return nil, loom.Malformed(fmt.Errorf("spark: ifly_search content: %w", err))
			}
			for _, m := range list {
				if s, ok := readSource(m); ok {
					srcs = append(srcs, source{s, idOf(m, "index")})
				}
			}
		}
	}
	var searches []loom.Part
	if searched {
		searches = []loom.Part{searchPart("", "", srcs)}
		r.Usage.WebSearches = 1
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}

// decodeTokenHub reads TokenHub's answer: its sources in the message's
// search_results, each with the index the answer cites, or in the
// deltas' search_results of a stream.
func decodeTokenHub(raw []byte) (*Answer, error) {
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] != '{' {
		return decodeTokenHubStream(raw)
	}
	var v struct {
		envelope
		Results []map[string]any `json:"search_results"`
		Choices []struct {
			Message struct {
				Results []map[string]any `json:"search_results"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, loom.Malformed(err)
	}
	if e := v.failure("tokenhub", nil); e != nil {
		return &Answer{Err: e}, nil
	}
	r, err := chatAnswer(raw)
	if err != nil {
		return nil, err
	}
	list := v.Results
	if len(v.Choices) > 0 && v.Choices[0].Message.Results != nil {
		list = v.Choices[0].Message.Results
	}
	var srcs []source
	for _, m := range list {
		if s, ok := readSource(m); ok {
			srcs = append(srcs, source{s, idOf(m, "index")})
		}
	}
	var searches []loom.Part
	if list != nil {
		searches = []loom.Part{searchPart("", "", srcs)}
		r.Usage.WebSearches = 1
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}

// decodeQianfan reads Baidu's AI search answer: its sources in
// references, each with the id that the answer's corner markers cite.
func decodeQianfan(raw []byte) (*Answer, error) {
	var v struct {
		envelope
		RequestID  string           `json:"request_id"`
		Safe       *bool            `json:"is_safe"`
		References []map[string]any `json:"references"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, loom.Malformed(err)
	}
	if e := v.failure("qianfan", nil); e != nil {
		return &Answer{Err: e}, nil
	}
	r, err := chatAnswer(raw)
	if err != nil {
		return nil, err
	}
	if r.ID == "" {
		r.ID = v.RequestID
	}
	if v.Safe != nil && !*v.Safe {
		r.Stop, r.RawStop = loom.StopContentFilter, "is_safe=false"
	}
	var srcs []source
	for _, m := range v.References {
		if s, ok := readSource(m); ok {
			srcs = append(srcs, source{s, idOf(m, "id")})
		}
	}
	var searches []loom.Part
	if len(v.References) > 0 {
		searches = []loom.Part{searchPart("", "", srcs)}
		r.Usage.WebSearches = 1
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}

// dashScopeFrame is one answer, or one event of an answer, of DashScope's
// native API.
type dashScopeFrame struct {
	RequestID string `json:"request_id"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Output    struct {
		Choices []struct {
			Message struct {
				Content          jsontext.Value `json:"content"`
				ReasoningContent string         `json:"reasoning_content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		SearchInfo struct {
			Results []map[string]any `json:"search_results"`
		} `json:"search_info"`
	} `json:"output"`
	Usage *struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
		InputDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		OutputDetails struct {
			ReasoningTokens int64 `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
		Plugins struct {
			Search struct {
				Count int64 `json:"count"`
			} `json:"search"`
		} `json:"plugins"`
	} `json:"usage"`
}

var dashScopeCodes = map[string]loom.ErrorKind{
	"Throttling": loom.ErrorRateLimit, "Throttling.RateQuota": loom.ErrorRateLimit, "Throttling.AllocationQuota": loom.ErrorRateLimit,
	"InvalidApiKey": loom.ErrorAuthentication, "Arrearage": loom.ErrorPermission, "AccessDenied": loom.ErrorPermission,
	"insufficient_quota": loom.ErrorRateLimit, "InternalError": loom.ErrorServer,
}

// decodeDashScope reads DashScope's native answer, an incremental event
// stream or one JSON body: the text of its frames joined, the sources
// of search_info with the index the answer cites, and the searches of
// usage.plugins.search.
func decodeDashScope(raw []byte) (*Answer, error) {
	var frames [][]byte
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '{' {
		frames = [][]byte{t}
	} else {
		sc := bufio.NewScanner(bytes.NewReader(raw))
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		for sc.Scan() {
			data, ok := bytes.CutPrefix(bytes.TrimSpace(sc.Bytes()), []byte("data:"))
			if !ok {
				continue
			}
			if data = bytes.TrimSpace(data); len(data) == 0 || string(data) == "[DONE]" {
				continue
			}
			frames = append(frames, bytes.Clone(data))
		}
		if err := sc.Err(); err != nil {
			return nil, loom.Malformed(err)
		}
	}
	r := &loom.Response{}
	var text, think strings.Builder
	var srcs []source
	finish, searched := "", false
	for _, data := range frames {
		var f dashScopeFrame
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, loom.Malformed(err)
		}
		if f.Code != "" {
			kind, ok := dashScopeCodes[f.Code]
			if !ok {
				kind = loom.ErrorInvalidRequest
			}
			return &Answer{Err: &loom.Error{Kind: kind, Status: loom.StatusOf(kind), Type: f.Code, Message: "dashscope: " + f.Code + ": " + f.Message}}, nil
		}
		if r.ID == "" {
			r.ID = f.RequestID
		}
		if len(f.Output.Choices) > 0 {
			c := f.Output.Choices[0]
			think.WriteString(c.Message.ReasoningContent)
			text.WriteString(dashScopeText(c.Message.Content))
			if c.FinishReason != "" && c.FinishReason != "null" {
				finish = c.FinishReason
			}
		}
		if f.Output.SearchInfo.Results != nil {
			searched = true
			for _, m := range f.Output.SearchInfo.Results {
				if s, ok := readSource(m); ok {
					srcs = append(srcs, source{s, idOf(m, "index")})
				}
			}
		}
		if u := f.Usage; u != nil {
			r.Usage = loom.Usage{
				Input: max(0, u.InputTokens-u.InputDetails.CachedTokens), CacheRead: u.InputDetails.CachedTokens,
				Output: u.OutputTokens, Reasoning: u.OutputDetails.ReasoningTokens, WebSearches: u.Plugins.Search.Count,
			}
		}
	}
	if finish == "" {
		return nil, loom.ErrTruncated
	}
	if think.Len() > 0 {
		r.Parts = append(r.Parts, loom.Part{Kind: loom.PartThinking, Text: think.String()})
	}
	r.Parts = append(r.Parts, loom.Text(text.String()))
	r.RawStop = finish
	switch finish {
	case "length":
		r.Stop = loom.StopMaxTokens
	case "tool_calls":
		r.Stop = loom.StopToolUse
	default:
		r.Stop = loom.StopEnd
	}
	var searches []loom.Part
	if searched {
		searches = []loom.Part{searchPart("", "", srcs)}
		if r.Usage.WebSearches == 0 {
			r.Usage.WebSearches = 1
		}
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}

// dashScopeText reads a content of DashScope's native API: a string, or
// text blocks.
func dashScopeText(c jsontext.Value) string {
	var s string
	if json.Unmarshal(c, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(c, &blocks)
	var b strings.Builder
	for _, x := range blocks {
		b.WriteString(x.Text)
	}
	return b.String()
}

// decodeTokenHubStream reads TokenHub's answer as an event stream, where
// the sources come only in the deltas.
func decodeTokenHubStream(raw []byte) (*Answer, error) {
	r, err := loom.CollectStream(bytes.NewReader(raw), openai.Compat)
	if err != nil {
		if e, ok := err.(*loom.Error); ok {
			return &Answer{Err: e}, nil
		}
		return nil, err
	}
	var srcs []source
	searched := false
	for _, data := range jsonValues(raw) {
		var f struct {
			Results []map[string]any `json:"search_results"`
			Choices []struct {
				Delta struct {
					Results []map[string]any `json:"search_results"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal(data, &f) != nil {
			continue
		}
		list := f.Results
		for _, c := range f.Choices {
			list = append(list, c.Delta.Results...)
		}
		for _, m := range list {
			searched = true
			if s, ok := readSource(m); ok {
				srcs = append(srcs, source{s, idOf(m, "index")})
			}
		}
	}
	var searches []loom.Part
	if searched {
		searches = []loom.Part{searchPart("", "", srcs)}
		r.Usage.WebSearches = 1
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}
