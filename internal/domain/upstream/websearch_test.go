package upstream

import (
	"encoding/json/jsontext"
	"testing"
)

func TestWebSearchValidate(t *testing.T) {
	for _, w := range []WebSearch{{}, {Mode: WebSearchOff}, {Mode: WebSearchNative, Adapter: SearchKimi, Options: map[string]jsontext.Value{"x": jsontext.Value(`1`)}}} {
		if err := w.Validate(); err != nil {
			t.Errorf("%+v: %v", w, err)
		}
	}
	for _, w := range []WebSearch{{Mode: "on"}, {Adapter: "bing"}, {Options: map[string]jsontext.Value{"": jsontext.Value(`1`)}}, {Options: map[string]jsontext.Value{"x": jsontext.Value(`{`)}}} {
		if err := w.Validate(); err == nil {
			t.Errorf("accepted %+v", w)
		}
	}
	p := Provider{Name: "p", WebSearch: &WebSearch{Mode: "x"}}
	if err := p.Validate(); err == nil {
		t.Error("a provider with a bad web_search")
	}
	if ValidRouteWebSearch("") != nil || ValidRouteWebSearch(WebSearchReject) != nil || ValidRouteWebSearch("maybe") == nil {
		t.Error("route modes")
	}
}

func TestResolveWebSearch(t *testing.T) {
	eps := map[string]Endpoint{
		DialectOpenAI:    {Dialect: DialectOpenAI, Base: "https://o", WebSearch: SearchZhipu},
		DialectAnthropic: {Dialect: DialectAnthropic, Base: "https://a"},
	}
	p := &Provider{Name: "glm"}
	r, why := ResolveWebSearch(p, eps, DialectAnthropic, "glm", "", false, true)
	if why != "" || r.Mode != WebSearchNative || r.Adapter != SearchZhipu || r.Endpoint.Dialect != DialectOpenAI {
		t.Errorf("preset adapter: %+v %q", r, why)
	}
	if _, why := ResolveWebSearch(p, eps, DialectResponses, "glm", "", true, true); why != SearchStateful {
		t.Errorf("stateful: %q", why)
	}
	if _, why := ResolveWebSearch(p, eps, DialectOpenAI, "glm", WebSearchReject, false, true); why != SearchRejected {
		t.Errorf("route reject: %q", why)
	}
	r, why = ResolveWebSearch(p, eps, DialectAnthropic, "glm", WebSearchOff, false, true)
	if why != "" || r.Mode != WebSearchOff || r.Endpoint.Dialect != DialectAnthropic {
		t.Errorf("off keeps the client's endpoint: %+v %q", r, why)
	}
	// Without the extension, a preset's adapter on another endpoint is
	// not used: the request goes where it would have gone.
	if r, why := ResolveWebSearch(p, eps, DialectAnthropic, "glm", "", false, false); why != "" || r.Mode != "" || r.Endpoint.Dialect != DialectAnthropic {
		t.Errorf("unasked move: %+v %q", r, why)
	}
	if r, why := ResolveWebSearch(p, eps, DialectOpenAI, "glm", "", false, false); why != "" || r.Adapter != SearchZhipu {
		t.Errorf("same endpoint: %+v %q", r, why)
	}
	// A provider's adapter needs its endpoint.
	p.WebSearch = &WebSearch{Adapter: SearchAnthropic}
	if r, why := ResolveWebSearch(p, eps, DialectOpenAI, "glm", "", false, true); why != "" || r.Endpoint.Dialect != DialectAnthropic {
		t.Errorf("own adapter: %+v %q", r, why)
	}
	p.WebSearch = &WebSearch{Adapter: SearchResponses}
	if _, why := ResolveWebSearch(p, eps, DialectOpenAI, "glm", "", false, true); why != SearchNoAdapter {
		t.Errorf("no endpoint: %q", why)
	}
	// Without an adapter: native is refused, nothing set is translated.
	plain := map[string]Endpoint{DialectOpenAI: {Dialect: DialectOpenAI}}
	if _, why := ResolveWebSearch(&Provider{WebSearch: &WebSearch{Mode: WebSearchNative}}, plain, DialectOpenAI, "m", "", false, true); why != SearchNoNative {
		t.Errorf("native without adapter: %q", why)
	}
	if r, why := ResolveWebSearch(&Provider{}, plain, DialectOpenAI, "m", "", false, true); why != "" || r.Mode != "" {
		t.Errorf("unset: %+v %q", r, why)
	}
	if _, why := ResolveWebSearch(&Provider{}, map[string]Endpoint{}, DialectOpenAI, "m", "", false, true); why != SearchNoAdapter {
		t.Errorf("no endpoint at all: %q", why)
	}
}

func TestAlwaysSearches(t *testing.T) {
	for model, want := range map[string]bool{
		"gpt-5-search-api": true, "gpt-5-search-api-2025-10-14": true, "gpt-4o-mini-search-preview": true, "openai/GPT-4o-search-preview": true,
		"gpt-5": false, "text-search-ada-doc-001": false, "my-search-api": false,
	} {
		if AlwaysSearches(model) != want {
			t.Errorf("%s: %t", model, !want)
		}
	}
}
