package websearch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/loom"
	"github.com/luminyra/loom/gemini"

	"github.com/luminyra/weir/internal/domain/upstream"
)

func init() {
	register(&Adapter{Name: upstream.SearchGemini, Wire: upstream.DialectGemini, Kind: Buffered, prepare: geminiSearch, decode: decodeGemini})
	register(&Adapter{Name: upstream.SearchPerplexity, Wire: upstream.DialectOpenAI, Kind: Buffered, prepare: perplexitySearch, decode: decodePerplexity})
	register(&Adapter{Name: upstream.SearchMistral, Wire: upstream.DialectOpenAI, Kind: Buffered, prepare: mistralConversations, decode: decodeMistral,
		url: func(base string, _ map[string]jsontext.Value) string { return base + "/conversations" }})
}

// ---------------------------------------------------------------- Gemini

// geminiSearch enables Google Search grounding on a Gemini generateContent body.
func geminiSearch(o object, _ *Ask, opts map[string]jsontext.Value, _ string) error {
	// Gemini selects streaming by URL method (:streamGenerateContent), never a body field.
	delete(o, "stream")
	var tools []jsontext.Value
	_ = o.get("tools", &tools)
	kept := tools[:0]
	for _, raw := range tools {
		var m map[string]jsontext.Value
		if json.Unmarshal(raw, &m) == nil {
			if _, ok := m["google_search"]; ok {
				continue
			}
			if _, ok := m["googleSearch"]; ok {
				continue
			}
		}
		kept = append(kept, raw)
	}
	gs := map[string]any{}
	merge(gs, opts)
	entry, _ := json.Marshal(map[string]any{"google_search": gs}, json.Deterministic(true))
	o.set("tools", append(kept, entry))
	return nil
}

// decodeGemini reads a Gemini generateContent response and turns its
// candidates[0].groundingMetadata into loom web search parts and citations.
// Gemini reports groundingSupport segment offsets in UTF-8 bytes; loom uses rune offsets.
func decodeGemini(raw []byte) (*Answer, error) {
	r, err := gemini.Dialect.DecodeResponse(raw)
	if err != nil {
		return nil, err
	}
	var body struct {
		Candidates []struct {
			GroundingMetadata *struct {
				WebSearchQueries []string `json:"webSearchQueries"`
				GroundingChunks  []struct {
					Web *struct {
						URI   string `json:"uri"`
						Title string `json:"title"`
					} `json:"web"`
				} `json:"groundingChunks"`
				GroundingSupports []struct {
					Segment struct {
						PartIndex  int    `json:"partIndex"`
						StartIndex int    `json:"startIndex"`
						EndIndex   int    `json:"endIndex"`
						Text       string `json:"text"`
					} `json:"segment"`
					GroundingChunkIndices []int `json:"groundingChunkIndices"`
				} `json:"groundingSupports"`
			} `json:"groundingMetadata"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, loom.Malformed(err)
	}
	if len(body.Candidates) == 0 || body.Candidates[0].GroundingMetadata == nil {
		return &Answer{Response: r}, nil
	}
	gm := body.Candidates[0].GroundingMetadata
	chunkByIdx := map[int]loom.Source{}
	var srcs []source
	for i, ch := range gm.GroundingChunks {
		if ch.Web == nil {
			continue
		}
		u := strings.TrimSpace(ch.Web.URI)
		if !webURL(u) {
			continue
		}
		s := loom.Source{URL: u, Title: strings.TrimSpace(ch.Web.Title)}
		chunkByIdx[i] = s
		srcs = append(srcs, source{Source: s})
	}
	var searches []loom.Part
	for i, q := range gm.WebSearchQueries {
		q = strings.TrimSpace(q)
		if i == 0 {
			searches = append(searches, searchPart("", q, srcs))
		} else {
			searches = append(searches, searchPart("", q, nil))
		}
	}
	if len(searches) == 0 && len(srcs) > 0 {
		searches = []loom.Part{searchPart("", "", srcs)}
	}
	if len(searches) > 0 {
		r.Usage.WebSearches = int64(len(searches))
	}

	// Collect indices of text parts to resolve Gemini's partIndex and UTF-8 byte spans.
	var textPartIdx []int
	for i, p := range r.Parts {
		if p.Kind == loom.PartText {
			textPartIdx = append(textPartIdx, i)
		}
	}
	if len(textPartIdx) > 0 {
		for _, sup := range gm.GroundingSupports {
			targetIdx := textPartIdx[0]
			if sup.Segment.PartIndex >= 0 && sup.Segment.PartIndex < len(textPartIdx) {
				targetIdx = textPartIdx[sup.Segment.PartIndex]
			}
			text := r.Parts[targetIdx].Text
			startRune, endRune := byteSpanToRunes(text, sup.Segment.StartIndex, sup.Segment.EndIndex)
			seen := map[int]bool{}
			for _, ci := range sup.GroundingChunkIndices {
				if seen[ci] {
					continue
				}
				seen[ci] = true
				src, ok := chunkByIdx[ci]
				if !ok {
					continue
				}
				r.Parts[targetIdx].Citations = append(r.Parts[targetIdx].Citations, loom.Citation{
					URL:   src.URL,
					Title: src.Title,
					Start: startRune,
					End:   endRune,
				})
			}
		}
	}

	if len(searches) > 0 {
		at := len(r.Parts)
		for i, p := range r.Parts {
			if p.Kind == loom.PartText || p.Kind == loom.PartToolCall {
				at = i
				break
			}
		}
		r.Parts = append(r.Parts[:at], append(searches, r.Parts[at:]...)...)
	}
	return &Answer{Response: r}, nil
}

// byteSpanToRunes converts a UTF-8 byte range [start, end) in s to Unicode rune offsets.
func byteSpanToRunes(s string, start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end > len(s) {
		end = len(s)
	}
	if start >= end {
		return 0, 0
	}
	for start > 0 && !utf8.RuneStart(s[start]) {
		start--
	}
	for end > start && end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	return utf8.RuneCountInString(s[:start]), utf8.RuneCountInString(s[:end])
}

// ---------------------------------------------------------------- Perplexity

// perplexitySearch sets Perplexity Sonar's web search parameters on a Chat Completions body.
func perplexitySearch(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
	ws := map[string]any{}
	_ = o.get("web_search_options", &ws)
	if ws == nil {
		ws = map[string]any{}
	}
	if a.Search.ContextSize != "" {
		ws["search_context_size"] = a.Search.ContextSize
	}
	if l := a.Search.Location; l != nil {
		loc := location(l)
		delete(loc, "type")
		if len(loc) > 0 {
			ws["user_location"] = loc
		}
	}
	if len(ws) > 0 {
		o.set("web_search_options", ws)
	} else {
		delete(o, "web_search_options")
	}
	var domains []string
	domains = append(domains, a.Search.AllowedDomains...)
	for _, b := range a.Search.BlockedDomains {
		if b != "" {
			domains = append(domains, "-"+strings.TrimPrefix(b, "-"))
		}
	}
	if len(domains) > 0 {
		o.set("search_domain_filter", domains)
	}
	if a.Freshness != "" {
		o.set("search_recency_filter", a.Freshness)
	}
	maps.Copy(o, opts)
	return nil
}

// decodePerplexity reads a Perplexity Sonar Chat Completions response, turning
// citations and search_results into loom web search parts and [N] citations.
func decodePerplexity(raw []byte) (*Answer, error) {
	r, err := chatAnswer(raw)
	if err != nil {
		return nil, err
	}
	var extra struct {
		Citations     []string         `json:"citations"`
		SearchResults []map[string]any `json:"search_results"`
		Usage         struct {
			NumSearchQueries int64 `json:"num_search_queries"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &extra); err != nil {
		return nil, loom.Malformed(err)
	}
	byURL := map[string]loom.Source{}
	var resultOrder []loom.Source
	for _, m := range extra.SearchResults {
		if s, ok := readSource(m); ok {
			if _, exists := byURL[s.URL]; !exists {
				byURL[s.URL] = s
				resultOrder = append(resultOrder, s)
			}
		}
	}
	var srcs []source
	seen := map[string]bool{}
	for i, c := range extra.Citations {
		u := strings.TrimSpace(c)
		if !webURL(u) {
			continue
		}
		s, ok := byURL[u]
		if !ok {
			s = loom.Source{URL: u}
		}
		srcs = append(srcs, source{Source: s, id: strconv.Itoa(i + 1)})
		seen[u] = true
	}
	for _, s := range resultOrder {
		if seen[s.URL] {
			continue
		}
		seen[s.URL] = true
		id := ""
		if len(extra.Citations) == 0 {
			id = strconv.Itoa(len(srcs) + 1)
		}
		srcs = append(srcs, source{Source: s, id: id})
	}
	var searches []loom.Part
	if len(srcs) > 0 || extra.Usage.NumSearchQueries > 0 {
		searches = []loom.Part{searchPart("", "", srcs)}
		r.Usage.WebSearches = max(extra.Usage.NumSearchQueries, 1)
	}
	attach(r, searches, srcs)
	return &Answer{Response: r}, nil
}

// ---------------------------------------------------------------- Mistral

// mistralConversations converts a Chat Completions body into Mistral's
// /v1/conversations request with the built-in web_search connector.
func mistralConversations(o object, a *Ask, opts map[string]jsontext.Value, model string) error {
	var msgs []map[string]jsontext.Value
	_ = o.get("messages", &msgs)
	var system []string
	var inputs []map[string]any
	for _, m := range msgs {
		var role string
		_ = json.Unmarshal(m["role"], &role)
		text := contentText(m["content"])
		if role == "system" || role == "developer" {
			if strings.TrimSpace(text) != "" {
				system = append(system, text)
			}
			continue
		}
		if role == "" {
			role = "user"
		}
		inputs = append(inputs, map[string]any{
			"type":    "message.input",
			"role":    role,
			"content": text,
		})
	}
	completionArgs := map[string]jsontext.Value{}
	if v, ok := o["max_completion_tokens"]; ok {
		completionArgs["max_tokens"] = v
	} else if v, ok := o["max_tokens"]; ok {
		completionArgs["max_tokens"] = v
	}
	for _, k := range []string{"temperature", "top_p"} {
		if v, ok := o[k]; ok {
			completionArgs[k] = v
		}
	}
	for k := range o {
		delete(o, k)
	}
	o.set("model", model)
	o.set("inputs", inputs)
	o.set("store", false)
	if len(system) > 0 {
		o.set("instructions", strings.Join(system, "\n\n"))
	}
	toolType := "web_search"
	if a.Strategy == "premium" || a.Strategy == "web_search_premium" {
		toolType = "web_search_premium"
	}
	if v, ok := opts["tool"]; ok {
		var custom string
		if json.Unmarshal(v, &custom) == nil && custom != "" {
			toolType = custom
		}
	}
	o.set("tools", []map[string]any{{"type": toolType}})
	if len(completionArgs) > 0 {
		o.set("completion_args", completionArgs)
	}
	for k, v := range opts {
		if k != "tool" {
			o[k] = v
		}
	}
	return nil
}

// decodeMistral reads a Mistral /v1/conversations response (conversation.response),
// extracting tool.execution search entries and message.output text + tool_reference blocks.
func decodeMistral(raw []byte) (*Answer, error) {
	var body struct {
		ConversationID string `json:"conversation_id"`
		Outputs        []struct {
			Type      string         `json:"type"`
			ID        string         `json:"id"`
			Name      string         `json:"name"`
			Arguments string         `json:"arguments"`
			Model     string         `json:"model"`
			Content   jsontext.Value `json:"content"`
		} `json:"outputs"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, loom.Malformed(err)
	}
	if body.ConversationID == "" && len(body.Outputs) == 0 {
		return nil, loom.Malformed(fmt.Errorf("mistral: empty conversation response"))
	}

	var (
		model     string
		textBuf   strings.Builder
		citations []loom.Citation
		srcs      []source
		seenURL   = map[string]bool{}
		queries   []string
		toolExecs int
	)

	addSource := func(u, title string) {
		if !webURL(u) || seenURL[u] {
			return
		}
		seenURL[u] = true
		srcs = append(srcs, source{Source: loom.Source{URL: u, Title: title}})
	}

	for _, out := range body.Outputs {
		switch out.Type {
		case "tool.execution":
			if strings.HasPrefix(out.Name, "web_search") {
				toolExecs++
				var args struct {
					Query string `json:"query"`
				}
				if json.Unmarshal([]byte(out.Arguments), &args) == nil && strings.TrimSpace(args.Query) != "" {
					queries = append(queries, strings.TrimSpace(args.Query))
				}
			}
		case "message.output":
			if out.Model != "" {
				model = out.Model
			}
			var s string
			if json.Unmarshal(out.Content, &s) == nil {
				textBuf.WriteString(s)
				continue
			}
			var chunks []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Tool  string `json:"tool"`
				Title string `json:"title"`
				URL   string `json:"url"`
			}
			if err := json.Unmarshal(out.Content, &chunks); err != nil {
				return nil, loom.Malformed(fmt.Errorf("mistral: message.output content: %w", err))
			}
			lastTextStart, lastTextEnd := 0, 0
			for _, ch := range chunks {
				switch ch.Type {
				case "text":
					lastTextStart = utf8.RuneCountInString(textBuf.String())
					textBuf.WriteString(ch.Text)
					lastTextEnd = utf8.RuneCountInString(textBuf.String())
				case "tool_reference":
					u := strings.TrimSpace(ch.URL)
					title := strings.TrimSpace(ch.Title)
					if !webURL(u) {
						continue
					}
					addSource(u, title)
					c := loom.Citation{URL: u, Title: title}
					if lastTextEnd > lastTextStart {
						c.Start, c.End = lastTextStart, lastTextEnd
					}
					citations = append(citations, c)
				}
			}
		}
	}

	var searches []loom.Part
	for i, q := range queries {
		if i == 0 {
			searches = append(searches, searchPart("", q, srcs))
		} else {
			searches = append(searches, searchPart("", q, nil))
		}
	}
	if len(searches) == 0 && (toolExecs > 0 || len(srcs) > 0) {
		searches = []loom.Part{searchPart("", "", srcs)}
	}

	r := &loom.Response{
		ID:    body.ConversationID,
		Model: model,
		Stop:  loom.StopEnd,
		Usage: loom.Usage{
			Input:       body.Usage.PromptTokens,
			Output:      body.Usage.CompletionTokens,
			WebSearches: int64(max(toolExecs, len(searches))),
		},
	}
	r.Parts = append(r.Parts, searches...)
	if textBuf.Len() > 0 || len(citations) > 0 {
		r.Parts = append(r.Parts, loom.Part{
			Kind:      loom.PartText,
			Text:      textBuf.String(),
			Citations: citations,
		})
	}
	return &Answer{Response: r}, nil
}
