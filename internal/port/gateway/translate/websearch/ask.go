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
// the member. A body that client cannot read is left to the caller,
// unless its extension is wrong.
func Detect(body []byte, client loom.Dialect) (*Ask, []byte, error) {
	hasExt := bytes.Contains(body, []byte(`"`+Member+`"`))
	if !hasExt && !mentions(body) {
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
	a := &Ask{Extension: ext != nil}
	found := false
	req, err := client.DecodeRequest(body)
	switch {
	case errors.Is(err, loom.ErrStateful):
		a.Stateful = true
		found = statefulSearch(body)
	case err != nil:
		if ext == nil {
			return nil, body, nil
		}
	case req.WebSearch != nil:
		a.Search, found = *req.WebSearch, true
	}
	if !found && ext == nil {
		return nil, body, nil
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

// mentions reports a body that may hold a search tool of any API.
func mentions(body []byte) bool {
	for _, s := range [][]byte{[]byte("web_search"), []byte("google_search"), []byte("googleSearch")} {
		if bytes.Contains(body, s) {
			return true
		}
	}
	return false
}

// statefulSearch reports a Responses web_search tool in a request that
// loom cannot decode because it continues a stored response.
func statefulSearch(body []byte) bool {
	var r struct {
		Tools []struct {
			Type string `json:"type"`
		} `json:"tools"`
	}
	if json.Unmarshal(body, &r) != nil {
		return false
	}
	return slices.ContainsFunc(r.Tools, func(t struct {
		Type string `json:"type"`
	}) bool {
		return isResponsesSearch(t.Type)
	})
}

func isResponsesSearch(t string) bool {
	return strings.HasPrefix(t, "web_search")
}

func isAnthropicSearch(t string) bool { return strings.HasPrefix(t, "web_search_") }

// Strip removes a request's search from an upstream body of dialect
// wire: the search tools, a tool choice that names one, and Chat
// Completions' web_search_options. It serves a provider whose web search
// is off.
func Strip(body []byte, wire string) ([]byte, error) {
	o, err := parse(body)
	if err != nil {
		return nil, err
	}
	switch wire {
	case "openai":
		delete(o, "web_search_options")
	case "responses", "anthropic":
		isSearch := isResponsesSearch
		if wire == "anthropic" {
			isSearch = isAnthropicSearch
		}
		var tools []map[string]jsontext.Value
		_ = o.get("tools", &tools)
		kept := tools[:0]
		for _, t := range tools {
			var typ string
			_ = json.Unmarshal(t["type"], &typ)
			if !isSearch(typ) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(o, "tools")
			delete(o, "tool_choice")
		} else {
			o.set("tools", kept)
			var choice struct {
				Type string `json:"type"`
				Name string `json:"name"`
			}
			if json.Unmarshal(o["tool_choice"], &choice) == nil && (isSearch(choice.Type) || choice.Type == "tool" && choice.Name == "web_search") {
				delete(o, "tool_choice")
			}
		}
		delete(o, "max_tool_calls")
	case "gemini":
		var tools []map[string]jsontext.Value
		_ = o.get("tools", &tools)
		kept := tools[:0]
		for _, t := range tools {
			delete(t, "google_search")
			delete(t, "googleSearch")
			if len(t) > 0 {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(o, "tools")
		} else {
			o.set("tools", kept)
		}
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
