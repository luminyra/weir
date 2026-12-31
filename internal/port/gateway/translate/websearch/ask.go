// Package websearch turns a request that asks to search the web into one
// vendor's native search mechanism, and reads what the vendor searched and
// cited back into loom's web search parts and citations, so that the
// client gets them in its own API whichever vendor answered.
//
// A request asks to search with its API's own tool (Responses'
// web_search tool, Chat Completions' web_search_options, Anthropic's
// web_search server tool, Gemini's google_search tool) or with weir's
// extension member weir_web_search, which every API takes. An [Adapter]
// rewrites the upstream body for one vendor: some vendors take the
// standard tools as they are, others need their own parameters or
// endpoint, and Kimi and the vendors searched through a function tool
// need several calls, which weir makes.
package websearch

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/port/gateway/translate/tools"
)

// Member is the extension member of a request that asks weir to search,
// and of a response that reports what was searched.
const Member = "weir_web_search"

// Ask is what a request asks of web search.
type Ask struct {
	// Search is the search and its options, from the API's own tool and
	// the extension.
	Search loom.WebSearch
	// MaxResults caps the results of each search, where the vendor takes
	// a number.
	MaxResults int
	// Strategy is a vendor's search strategy or engine, such as
	// DashScope's search_strategy or Zhipu's search_engine.
	Strategy string
	// Freshness limits results to the past day, week, month or year,
	// where the vendor can.
	Freshness string
	// Raw asks for the vendor's own search payloads in the response.
	Raw bool
	// RequireEvidence rejects buffered answers without search results.
	RequireEvidence bool
	// AcceptDirect keeps an answer even when the requested tool did not run.
	AcceptDirect bool
	// Extension reports that the request carried weir_web_search.
	Extension bool
	// Vendor reports a request that asked only with a vendor's own members
	// or tools, such as Qwen's enable_search, which weir passes on as they
	// are.
	Vendor bool
	// Stateful reports a Responses request that continues a stored
	// response, which only its own API can serve.
	Stateful bool
}

// extension is the weir_web_search member of a request.
type extension struct {
	RequireEvidence bool     `json:"require_evidence"`
	AcceptDirect    bool     `json:"accept_direct"`
	Force           *bool    `json:"force"`
	MaxResults      int      `json:"max_results"`
	MaxSearches     int      `json:"max_searches"`
	Strategy        string   `json:"strategy"`
	Freshness       string   `json:"freshness"`
	Country         string   `json:"country"`
	Region          string   `json:"region"`
	City            string   `json:"city"`
	Timezone        string   `json:"timezone"`
	AllowedDomains  []string `json:"allowed_domains"`
	BlockedDomains  []string `json:"blocked_domains"`
	ContextSize     string   `json:"context_size"`
	Raw             bool     `json:"raw"`
}

// ErrExtension reports a weir_web_search member weir cannot read.
var ErrExtension = errors.New("weir_web_search")

func (e *extension) validate() error {
	switch {
	case e.MaxResults < 0 || e.MaxResults > 50:
		return fmt.Errorf("%w.max_results must be between 1 and 50", ErrExtension)
	case e.MaxSearches < 0 || e.MaxSearches > 20:
		return fmt.Errorf("%w.max_searches must be between 1 and 20", ErrExtension)
	case !slices.Contains([]string{"", "day", "week", "month", "year"}, e.Freshness):
		return fmt.Errorf(`%w.freshness must be "day", "week", "month" or "year"`, ErrExtension)
	case !slices.Contains([]string{"", "low", "medium", "high"}, e.ContextSize):
		return fmt.Errorf(`%w.context_size must be "low", "medium" or "high"`, ErrExtension)
	}
	return nil
}

// Detect reads whether a request body of dialect client asks to search,
// and removes the weir_web_search member from it. It returns a nil Ask
// for a request that does not ask, and the body unchanged unless it held
// the member. A body that is not JSON is left to the caller, unless its
// extension is wrong.
func Detect(body []byte, client loom.Dialect) (*Ask, []byte, error) {
	hasExt := bytes.Contains(body, []byte(`"`+Member+`"`))
	standard, vendor := asks(body, client.Name())
	if !hasExt && !standard && !vendor {
		return nil, body, nil
	}
	var ext *extension
	if hasExt {
		obj, err := rewrite.Members(body)
		if err != nil || obj == nil {
			return nil, body, nil
		}
		if v, ok := obj.Get(Member); ok {
			if v.Kind() != 'n' {
				ext = new(extension)
				if err := json.Unmarshal(v, ext); err != nil {
					return nil, body, fmt.Errorf("%w: %v", ErrExtension, err)
				}
				if ext.RequireEvidence && ext.AcceptDirect {
					return nil, body, fmt.Errorf("%w.accept_direct conflicts with require_evidence", ErrExtension)
				}
				if ext.RequireEvidence || ext.AcceptDirect {
					var stream bool
					if b, ok := obj.Get("stream"); ok {
						_ = json.Unmarshal(b, &stream)
					}
					if stream || ext.Force == nil || !*ext.Force {
						if ext.AcceptDirect {
							return nil, body, fmt.Errorf("%w.accept_direct requires force and a non-streaming response", ErrExtension)
						}
						return nil, body, fmt.Errorf("%w.require_evidence requires force and a non-streaming response", ErrExtension)
					}
				}
				if err := ext.validate(); err != nil {
					return nil, body, err
				}
			}
			obj = slices.DeleteFunc(obj, func(m rewrite.Member) bool { return m.Name == Member })
			body = obj.Encode()
		}
	}
	if !standard && !vendor && ext == nil {
		return nil, body, nil
	}
	a := &Ask{Extension: ext != nil, Vendor: ext == nil && !standard}
	req, err := client.DecodeRequest(body)
	switch {
	case errors.Is(err, loom.ErrStateful):
		a.Stateful = true
	case err == nil && req.WebSearch != nil:
		a.Search = *req.WebSearch
	}
	if ext != nil {
		ext.apply(a)
	}
	return a, body, nil
}

func (e *extension) apply(a *Ask) {
	a.RequireEvidence = e.RequireEvidence
	a.AcceptDirect = e.AcceptDirect
	s := &a.Search
	if e.Force != nil {
		s.Required = *e.Force
	}
	if e.MaxSearches > 0 {
		s.MaxUses = e.MaxSearches
	}
	if e.Country != "" || e.Region != "" || e.City != "" || e.Timezone != "" {
		s.Location = &loom.Location{Country: e.Country, Region: e.Region, City: e.City, Timezone: e.Timezone}
	}
	if len(e.AllowedDomains) > 0 {
		s.AllowedDomains = e.AllowedDomains
	}
	if len(e.BlockedDomains) > 0 {
		s.BlockedDomains = e.BlockedDomains
	}
	if e.ContextSize != "" {
		s.ContextSize = e.ContextSize
	}
	a.MaxResults, a.Strategy, a.Freshness, a.Raw = e.MaxResults, e.Strategy, e.Freshness, e.Raw
}

// vendorMembers are the members with which vendors' chat APIs turn on their
// web search: Qwen's, xAI's, Baidu's and Hunyuan's.
var vendorMembers = []string{"enable_search", "search_parameters", "web_search", "enable_enhancement", "force_search_enhancement"}

// asks reads whether a request of a dialect asks to search the web: with the
// standard tool or member of its API, or as a vendor of that API has it.
func asks(body []byte, dialect string) (standard, vendor bool) {
	_ = rewrite.Each(body, func(name string, v jsontext.Value) {
		switch {
		case name == "tools" && dialect == "gemini":
			for _, t := range list(v) {
				_ = rewrite.Each(t, func(name string, _ jsontext.Value) {
					s, o := geminiSearchTool(name)
					standard, vendor = standard || s, vendor || o
				})
			}
		case dialect == "gemini":
		case name == "tools" || name == "input":
			found := len(tools.Find(dialect, name, v, isSearch(dialect))) > 0
			standard, vendor = standard || found && dialect != "openai", vendor || found && dialect == "openai"
		case name == "web_search_options" && dialect == "openai":
			standard = standard || v.Kind() != 'n'
		case name == "web_search_options" || slices.Contains(vendorMembers, name):
			vendor = vendor || turnsOn(v)
		}
	})
	return standard, vendor
}

// turnsOn reads a vendor's switch: true, or an object that does not say
// otherwise.
func turnsOn(v jsontext.Value) bool {
	switch v.Kind() {
	case 'n', 'f':
		return false
	case '{':
		var o struct {
			Enable jsontext.Value `json:"enable"`
			Mode   jsontext.Value `json:"mode"`
		}
		_ = json.Unmarshal(v, &o)
		return o.Enable.Kind() != 'f' && string(o.Mode) != `"off"`
	}
	return true
}

// list returns the elements of a JSON array. The Gemini API takes a single
// object for a list of one.
func list(v jsontext.Value) []jsontext.Value {
	var out []jsontext.Value
	switch v.Kind() {
	case '[':
		_ = json.Unmarshal(v, &out)
	case '{':
		out = append(out, v)
	}
	return out
}

// isSearch reports the tools of a dialect that search the web: the standard
// one, or in Chat Completions, which has none, a vendor's.
func isSearch(dialect string) func(*tools.Tool) bool {
	return func(t *tools.Tool) bool {
		switch dialect {
		case "responses":
			return isResponsesSearch(t.Type)
		case "anthropic":
			return isAnthropicSearch(t.Type)
		}
		return strings.HasPrefix(t.Type, "web_search") || t.Function == kimiBuiltin
	}
}

// geminiSearchTool reports a member of a Gemini tool that searches the web:
// Google Search, or one of its older and enterprise forms. The API takes its
// name in camel and in snake case.
func geminiSearchTool(name string) (standard, vendor bool) {
	switch strings.ToLower(strings.ReplaceAll(name, "_", "")) {
	case "googlesearch":
		return true, false
	case "googlesearchretrieval", "enterprisewebsearch":
		return false, true
	}
	return false, false
}

func isResponsesSearch(t string) bool {
	return strings.HasPrefix(t, "web_search")
}

func isAnthropicSearch(t string) bool { return strings.HasPrefix(t, "web_search_") }

// Strip removes a request's search from an upstream body of dialect
// wire: the search tools, wherever a request may bring them, a tool choice that
// names one, Chat Completions'
// web_search_options and the vendors' switches. It serves a provider whose
// web search is off.
func Strip(body []byte, wire string) ([]byte, error) {
	o, err := parse(body)
	if err != nil {
		return nil, err
	}
	if wire != "gemini" {
		delete(o, "web_search_options")
		for _, name := range vendorMembers {
			delete(o, name)
		}
	}
	names := map[string]bool{"web_search": true, kimiBuiltin: true} // what a tool choice may call the search
	had := list(o["tools"])
	var kept []jsontext.Value
	cut := wire == "gemini"
	if wire == "gemini" {
		for _, t := range had {
			// The tool may hold others beside.
			var m map[string]jsontext.Value
			_ = json.Unmarshal(t, &m)
			n := len(m)
			for name := range m {
				if s, v := geminiSearchTool(name); s || v {
					delete(m, name)
				}
			}
			if len(m) < n {
				if len(m) == 0 {
					continue
				}
				t, _ = json.Marshal(m, json.Deterministic(true))
			}
			kept = append(kept, t)
		}
	} else {
		for _, name := range []string{"tools", "input"} {
			if v, ok := tools.Cut(wire, name, o[name], isSearch(wire)); ok {
				o[name], cut = v, true
			}
		}
		kept = list(o["tools"])
	}
	switch {
	case len(had) == 0 && wire != "responses":
	case len(kept) == 0:
		delete(o, "tools")
		delete(o, "tool_choice")
	case cut:
		o.set("tools", kept)
		var choice struct {
			Type     string `json:"type"`
			Name     string `json:"name"`
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		}
		if json.Unmarshal(o["tool_choice"], &choice) == nil && (strings.HasPrefix(choice.Type, "web_search") || choice.Type == "tool" && names[choice.Name] || names[choice.Function.Name]) {
			delete(o, "tool_choice")
		}
	}
	if wire == "responses" || wire == "anthropic" {
		delete(o, "max_tool_calls")
	}
	return o.encode()
}

// object is a JSON object whose members keep their bytes.
type object map[string]jsontext.Value

func parse(body []byte) (object, error) {
	var o object
	if err := json.Unmarshal(body, &o); err != nil {
		return nil, err
	}
	if o == nil {
		return nil, errors.New("websearch: the body is not a JSON object")
	}
	return o, nil
}

func (o object) get(name string, v any) error {
	raw, ok := o[name]
	if !ok {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func (o object) set(name string, v any) {
	b, err := json.Marshal(v, json.Deterministic(true))
	if err == nil {
		o[name] = b
	}
}

func (o object) has(name string) bool {
	v, ok := o[name]
	return ok && v.Kind() != 'n'
}

func (o object) encode() ([]byte, error) { return json.Marshal(o, json.Deterministic(true)) }

// merge writes members over an object, as a provider's options do.
func merge(dst map[string]any, opts map[string]jsontext.Value) {
	for k, v := range opts {
		dst[k] = v
	}
}
