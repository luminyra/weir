package upstream

import (
	"encoding/json/jsontext"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain"
)

// The web search modes of a provider or a route: how it serves a request
// that asks to search the web.
const (
	// WebSearchNative searches with the provider's own mechanism, its
	// adapter's, and refuses the request where the provider has none. It
	// is the default of a provider whose preset names an adapter.
	WebSearchNative = "native"
	// WebSearchOff serves the request without searching: weir removes
	// the search tool from it. A request that requires search with
	// weir_web_search is refused instead.
	WebSearchOff = "off"
	// WebSearchReject refuses every request that asks to search.
	WebSearchReject = "reject"
)

// WebSearchModes lists the modes.
var WebSearchModes = []string{WebSearchNative, WebSearchOff, WebSearchReject}

// The web search adapters: each turns a request that asks to search into
// one vendor's native mechanism and reads the vendor's sources back.
const (
	// SearchResponses is the Responses API's web_search tool, as OpenAI
	// and Azure OpenAI serve it.
	SearchResponses = "responses"
	// SearchArk is Volcengine Ark's Responses web_search tool, at
	// /responses of the provider's openai endpoint.
	SearchArk = "ark"
	// SearchXAI is xAI's Responses web_search tool.
	SearchXAI = "xai"
	// SearchAnthropic is Anthropic's web_search server tool.
	SearchAnthropic = "anthropic"
	// SearchOpenAI is Chat Completions' web_search_options, which
	// OpenAI's search models take.
	SearchOpenAI = "openai"
	// SearchDashScope is DashScope's native generation API with
	// enable_search, for Qwen on Bailian.
	SearchDashScope = "dashscope"
	// SearchZhipu is Zhipu's web_search tool.
	SearchZhipu = "zhipu"
	// SearchSpark is iFlytek Spark's web_search tool.
	SearchSpark = "spark"
	// SearchTokenHub is Tencent TokenHub's web_search_options, for
	// Hunyuan.
	SearchTokenHub = "tokenhub"
	// SearchQianfan is Baidu Qianfan's AI search API, for ERNIE.
	SearchQianfan = "qianfan"
	// SearchKimi is Moonshot's builtin $web_search function, whose calls
	// weir echoes back until Kimi answers.
	SearchKimi = "kimi"
	// SearchKimiTools is Moonshot's search_pro search API, called by weir
	// for the searches Kimi asks for through a function tool.
	SearchKimiTools = "kimi-search"
	// SearchDeepSeek is DeepSeek's search API, called by weir for the
	// searches the model asks for through a function tool.
	SearchDeepSeek = "deepseek"
	// SearchGemini is Google Gemini's google_search grounding tool.
	SearchGemini = "gemini"
	// SearchPerplexity is Perplexity's Sonar web-grounded Chat Completions API.
	SearchPerplexity = "perplexity"
	// SearchMistral is Mistral's Conversations API web_search connector.
	SearchMistral = "mistral"
)

// SearchAdapters lists the adapters, with the endpoint each needs.
var SearchAdapters = map[string]string{
	SearchResponses: DialectResponses, SearchArk: DialectOpenAI, SearchXAI: DialectResponses,
	SearchAnthropic: DialectAnthropic,
	SearchOpenAI:    DialectOpenAI, SearchDashScope: DialectOpenAI, SearchZhipu: DialectOpenAI, SearchSpark: DialectOpenAI,
	SearchTokenHub: DialectOpenAI, SearchQianfan: DialectOpenAI, SearchKimi: DialectOpenAI, SearchKimiTools: DialectOpenAI,
	SearchDeepSeek: DialectOpenAI, SearchGemini: DialectGemini, SearchPerplexity: DialectOpenAI, SearchMistral: DialectOpenAI,
}

// AlwaysSearches reports OpenAI's search models of Chat Completions, such as
// gpt-5-search-api and gpt-4o-search-preview, by their name: they search the web
// for every request, also for one that does not ask to.
func AlwaysSearches(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "gpt-") && (strings.Contains(m, "-search-api") || strings.Contains(m, "-search-preview"))
}

// WebSearch is how a provider serves requests that ask to search the web.
type WebSearch struct {
	// Mode is WebSearchNative, WebSearchOff or WebSearchReject; empty is
	// native when the provider has an adapter, and otherwise leaves the
	// request as weir translates it, without searching.
	Mode string `json:"mode,omitempty"`
	// Adapter names the native mechanism, one of SearchAdapters; empty
	// uses the preset's for the endpoint the request goes to.
	Adapter string `json:"adapter,omitempty"`
	// Options are the adapter's own parameters, merged last into the
	// vendor's search settings, such as DashScope's search_options or
	// Ark's tool members. See the README's Web search section.
	Options map[string]jsontext.Value `json:"options,omitempty"`
}

// Validate checks the setting.
func (w *WebSearch) Validate() error {
	if w.Mode != "" && !slices.Contains(WebSearchModes, w.Mode) {
		return domain.Invalid("web_search.mode", "must be one of "+strings.Join(WebSearchModes, ", "))
	}
	if _, ok := SearchAdapters[w.Adapter]; w.Adapter != "" && !ok {
		names := make([]string, 0, len(SearchAdapters))
		for n := range SearchAdapters {
			names = append(names, n)
		}
		slices.Sort(names)
		return domain.Invalid("web_search.adapter", "must be one of "+strings.Join(names, ", "))
	}
	for k, v := range w.Options {
		if k == "" {
			return domain.Invalid("web_search.options", "names an empty member")
		}
		if !jsontext.Value(v).IsValid() {
			return domain.Invalid("web_search.options."+k, "must be JSON")
		}
	}
	return nil
}

// ValidRouteWebSearch checks a route's web search mode, which overrides
// its providers' modes; empty leaves them.
func ValidRouteWebSearch(mode string) error {
	if mode != "" && !slices.Contains(WebSearchModes, mode) {
		return domain.Invalid("web_search", "must be one of "+strings.Join(WebSearchModes, ", ")+", or empty")
	}
	return nil
}

// SearchRoute is how a provider serves one request that asks to search
// the web.
type SearchRoute struct {
	// Mode is WebSearchNative, WebSearchOff, or empty for a provider
	// without an adapter or a setting, which gets the request as it is
	// translated.
	Mode string
	// Adapter names the native mechanism of a native route.
	Adapter string
	// Endpoint is the endpoint the request goes to: the adapter's.
	Endpoint Endpoint
}

// Why a provider cannot serve a request that asks to search. They are
// also the machine-readable codes of the client's error.
const (
	SearchRejected  = "web_search_rejected"
	SearchNoNative  = "web_search_unsupported"
	SearchNoForce   = "web_search_off"
	SearchStateful  = "web_search_stateful"
	SearchNoAdapter = "web_search_no_endpoint"
	// SearchMissing is the code of an answer a loop vendor gave without
	// the search the request required.
	SearchMissing = "web_search_missing"
)

// ResolveWebSearch decides how provider p, with its resolved endpoints,
// serves a request of dialect client to model that asks to search.
// routeMode is the route's override of the provider's mode; extension
// reports a request that asked with weir_web_search. A request that asked
// only with its API's own tool takes a preset's adapter only on the
// endpoint it would go to anyway, so that it is not moved to another
// endpoint unasked. It returns the reason the provider cannot serve it,
// or "".
func ResolveWebSearch(p *Provider, eps map[string]Endpoint, client, model, routeMode string, stateful, extension bool) (SearchRoute, string) {
	mode, adapter := routeMode, ""
	if p.WebSearch != nil {
		if mode == "" {
			mode = p.WebSearch.Mode
		}
		adapter = p.WebSearch.Adapter
	}
	if adapter == "" {
		for _, d := range preference[client] {
			if e, ok := eps[d]; ok && e.WebSearch != "" && e.Serves(model) {
				adapter = e.WebSearch
				break
			}
		}
		if adapter != "" && mode == "" && !extension {
			if e, ok := Choose(eps, client, model, stateful); ok && e.Dialect != SearchAdapters[adapter] {
				adapter = ""
			}
		}
	}
	if mode == "" && adapter != "" {
		mode = WebSearchNative
	}
	switch mode {
	case WebSearchReject:
		return SearchRoute{}, SearchRejected
	case WebSearchNative:
		if adapter == "" {
			return SearchRoute{}, SearchNoNative
		}
		d := SearchAdapters[adapter]
		e, ok := eps[d]
		if !ok || !e.Serves(model) {
			return SearchRoute{}, SearchNoAdapter
		}
		if stateful && d != client {
			return SearchRoute{}, SearchStateful
		}
		return SearchRoute{Mode: mode, Adapter: adapter, Endpoint: e}, ""
	}
	e, ok := Choose(eps, client, model, stateful)
	if !ok {
		return SearchRoute{}, SearchNoAdapter
	}
	return SearchRoute{Mode: mode, Endpoint: e}, ""
}
