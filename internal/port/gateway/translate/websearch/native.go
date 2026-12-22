package websearch

import (
	"encoding/json/jsontext"
	"slices"

	"github.com/luminyra/loom/anthropic"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// sourcesInclude asks OpenAI's Responses API for the sources of each
// search, which the answer otherwise leaves out.
const sourcesInclude = "web_search_call.action.sources"

func init() {
	register(&Adapter{Name: upstream.SearchResponses, Wire: upstream.DialectResponses, Kind: Native, prepare: responsesTool(upstream.SearchResponses)})
	register(&Adapter{Name: upstream.SearchArk, Wire: upstream.DialectResponses, Kind: Native, prepare: responsesTool(upstream.SearchArk),
		url: func(base string, _ map[string]jsontext.Value) string { return base + "/responses" }})
	register(&Adapter{Name: upstream.SearchXAI, Wire: upstream.DialectResponses, Kind: Native, prepare: responsesTool(upstream.SearchXAI)})
	register(&Adapter{Name: upstream.SearchAnthropic, Wire: upstream.DialectAnthropic, Kind: Native, prepare: anthropicTool})
	register(&Adapter{Name: upstream.SearchOpenAI, Wire: upstream.DialectOpenAI, Kind: Native, prepare: chatOptions})
}

// responsesTool completes the web_search tool of a Responses body, as
// OpenAI, Volcengine Ark and xAI take it.
func responsesTool(vendor string) func(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
	return func(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
		tools, i, tool := searchTool(o, isResponsesSearch, map[string]any{"type": "web_search"})
		s := a.Search
		switch vendor {
		case upstream.SearchArk:
			// Ark's tool takes a result limit and a location; it has no
			// domain filters or context size.
			delete(tool, "filters")
			delete(tool, "search_context_size")
			if a.MaxResults > 0 {
				tool["limit"] = a.MaxResults
			}
			if s.Location != nil {
				tool["user_location"] = location(s.Location)
			}
		case upstream.SearchXAI:
			filters := map[string]any{}
			if len(s.AllowedDomains) > 0 {
				filters["allowed_domains"] = s.AllowedDomains
			}
			if len(s.BlockedDomains) > 0 {
				filters["excluded_domains"] = s.BlockedDomains
			}
			if len(filters) > 0 {
				tool["filters"] = filters
			} else if f, ok := tool["filters"].(map[string]any); ok {
				if b, ok := f["blocked_domains"]; ok {
					f["excluded_domains"] = b
					delete(f, "blocked_domains")
				}
			}
			delete(tool, "user_location")
			delete(tool, "search_context_size")
		default:
			filters, _ := tool["filters"].(map[string]any)
			if filters == nil {
				filters = map[string]any{}
			}
			if len(s.AllowedDomains) > 0 {
				filters["allowed_domains"] = s.AllowedDomains
			}
			if len(s.BlockedDomains) > 0 {
				filters["blocked_domains"] = s.BlockedDomains
			}
			if len(filters) > 0 {
				tool["filters"] = filters
			}
			if s.Location != nil {
				tool["user_location"] = location(s.Location)
			}
			if s.ContextSize != "" {
				tool["search_context_size"] = s.ContextSize
			}
		}
		merge(tool, opts)
		putTool(o, tools, i, tool)
		if s.Required {
			if onlySearch(tools, isResponsesSearch) {
				o.set("tool_choice", "required")
			} else {
				o.set("tool_choice", map[string]any{"type": tool["type"]})
			}
		}
		var include []string
		_ = o.get("include", &include)
		switch vendor {
		case upstream.SearchResponses:
			if s.MaxUses > 0 {
				o.set("max_tool_calls", s.MaxUses)
			}
			if !slices.Contains(include, sourcesInclude) {
				o.set("include", append(include, sourcesInclude))
			}
		default:
			// Ark and xAI answer with the sources as they are, and
			// PeakGEO's reference payloads send neither member.
			delete(o, "max_tool_calls")
			if include = slices.DeleteFunc(include, func(s string) bool { return s == sourcesInclude }); len(include) == 0 {
				delete(o, "include")
			} else {
				o.set("include", include)
			}
		}
		return nil
	}
}

// anthropicTool completes Anthropic's web_search server tool.
func anthropicTool(o object, a *Ask, opts map[string]jsontext.Value, model string) error {
	tools, i, tool := searchTool(o, isAnthropicSearch, map[string]any{"type": "web_search_20250305", "name": "web_search"})
	s := a.Search
	if s.MaxUses > 0 {
		tool["max_uses"] = s.MaxUses
	}
	if len(s.AllowedDomains) > 0 {
		tool["allowed_domains"] = s.AllowedDomains
	}
	if len(s.BlockedDomains) > 0 {
		tool["blocked_domains"] = s.BlockedDomains
	}
	if s.Location != nil {
		tool["user_location"] = location(s.Location)
	}
	merge(tool, opts)
	putTool(o, tools, i, tool)
	// Anthropic refuses a forced tool while the model thinks, and the newest
	// models refuse it always.
	if s.Required && !thinking(o) && anthropic.AcceptsForcedTool(model) {
		name, _ := tool["name"].(string)
		o.set("tool_choice", map[string]any{"type": "tool", "name": name})
	}
	return nil
}

// chatOptions completes Chat Completions' web_search_options, which
// OpenAI's search models take.
func chatOptions(o object, a *Ask, opts map[string]jsontext.Value, _ string) error {
	ws := map[string]any{}
	_ = o.get("web_search_options", &ws)
	if ws == nil {
		ws = map[string]any{}
	}
	if l := a.Search.Location; l != nil {
		approx := location(l)
		delete(approx, "type")
		ws["user_location"] = map[string]any{"type": "approximate", "approximate": approx}
	}
	if a.Search.ContextSize != "" {
		ws["search_context_size"] = a.Search.ContextSize
	}
	merge(ws, opts)
	o.set("web_search_options", ws)
	return nil
}
