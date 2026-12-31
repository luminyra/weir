package websearch

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// Kind is how an adapter reaches its vendor's search.
type Kind uint8

// The kinds of adapter.
const (
	// Native vendors take their API's standard search tool: loom
	// translates the request, the answer and the stream, citations
	// included.
	Native Kind = iota + 1
	// Buffered vendors answer one call with their own search fields,
	// which weir reads from the whole answer.
	Buffered
	// Loop vendors answer with tool calls that weir completes, Kimi's
	// builtin $web_search or a function whose searches weir runs, until
	// the model answers.
	Loop
)

// Adapter turns requests into one vendor's native search.
type Adapter struct {
	// Name is the adapter's name, one of upstream.SearchAdapters.
	Name string
	// Wire is the dialect of the upstream body, which loom encodes and,
	// for a native adapter, decodes.
	Wire string
	Kind Kind
	// Stream asks the vendor for an event stream, which a buffered
	// adapter reads whole.
	Stream bool
	// streamOption lets a provider's option "stream" ask for one.
	streamOption bool
	// url, when set, is the URL of the call at an endpoint base.
	url func(base string, opts map[string]jsontext.Value) string
	// header holds request headers the vendor needs.
	header map[string]string
	// prepare edits the upstream body, in Wire's dialect.
	prepare func(o object, a *Ask, opts map[string]jsontext.Value, model string) error
	// decode reads a buffered vendor's answer.
	decode func(raw []byte) (*Answer, error)
	// tools runs a function tool's searches; nil for Kimi's builtin.
	tools *toolSearch
}

// Answer is a vendor's answer read whole.
type Answer struct {
	// Response is the answer with its searches and citations.
	Response *loom.Response
	// Err is an error the vendor reported in an answer of HTTP status
	// 200, as some do.
	Err *loom.Error
}

var adapters = map[string]*Adapter{}

func register(a *Adapter) {
	if upstream.SearchAdapters[a.Name] == "" {
		panic("websearch: adapter " + a.Name + " is not in upstream.SearchAdapters")
	}
	adapters[a.Name] = a
}

// Lookup returns the adapter of a name.
func Lookup(name string) (*Adapter, bool) {
	a, ok := adapters[name]
	return a, ok
}

// URL returns the URL of the call at an endpoint base, or "" for the
// operation's usual URL in Wire's dialect.
func (ad *Adapter) URL(base string, opts map[string]jsontext.Value) string {
	if ad.url == nil {
		return ""
	}
	return ad.url(strings.TrimRight(base, "/"), opts)
}

// Streams reports whether the vendor is asked for an event stream, for a
// buffered or loop adapter, with a provider's options.
func (ad *Adapter) Streams(opts map[string]jsontext.Value) bool {
	if ad.streamOption {
		if v, ok := opts["stream"]; ok {
			return string(v) == "true"
		}
	}
	return ad.Stream
}

// Header returns the request headers the vendor needs.
func (ad *Adapter) Header() map[string]string { return ad.header }

// LimitAt is the path of the member that limits the output in a prepared body,
// or "" where Wire's dialect has it.
func (ad *Adapter) LimitAt(model string) string {
	switch {
	case ad.Name == upstream.SearchDashScope:
		return "parameters.max_tokens"
	case ad.Name == upstream.SearchMistral:
		return "completion_args.max_tokens"
	case ad.Name == upstream.SearchQianfan, ad.Name == upstream.SearchSpark && sparkMaaS(model):
		return "max_completion_tokens"
	}
	return ""
}

// Prepare edits an upstream body of dialect Wire so that it searches as
// the vendor does: it adds or completes the search tool or parameters
// with the request's options, then opts, the provider's own. A buffered
// or loop adapter asks for an answer whole.
func (ad *Adapter) Prepare(body []byte, a *Ask, opts map[string]jsontext.Value, model string) ([]byte, error) {
	o, err := parse(body)
	if err != nil {
		return nil, err
	}
	if ad.Kind != Native {
		delete(o, "stream_options")
		o.set("stream", ad.Streams(opts))
	}
	if err := ad.prepare(o, a, opts, model); err != nil {
		return nil, err
	}
	return o.encode()
}

// Decode reads a buffered vendor's answer.
func (ad *Adapter) Decode(raw []byte) (*Answer, error) { return ad.decode(raw) }

// searchTool finds the search tool among a body's tools, or appends def.
func searchTool(o object, isSearch func(string) bool, def map[string]any) ([]jsontext.Value, int, map[string]any) {
	var tools []jsontext.Value
	_ = o.get("tools", &tools)
	for i, t := range tools {
		var m map[string]any
		if json.Unmarshal(t, &m) != nil {
			continue
		}
		if typ, _ := m["type"].(string); isSearch(typ) {
			return tools, i, m
		}
	}
	return append(tools, nil), len(tools), def
}

func putTool(o object, tools []jsontext.Value, i int, tool map[string]any) {
	b, _ := json.Marshal(tool, json.Deterministic(true))
	tools[i] = b
	o.set("tools", tools)
}

// onlySearch reports tools that are all search tools.
func onlySearch(tools []jsontext.Value, isSearch func(string) bool) bool {
	for _, t := range tools {
		var v struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(t, &v) != nil || !isSearch(v.Type) {
			return false
		}
	}
	return true
}

// thinking reports a request that has a model think, which some vendors
// do not let force a tool.
func thinking(o object) bool {
	var t struct {
		Type string `json:"type"`
	}
	if o.get("thinking", &t) == nil && (t.Type == "enabled" || t.Type == "adaptive") {
		return true
	}
	return false
}

// thinkingOff reports a request that turns thinking off, which lets
// Kimi and DeepSeek take a forced tool.
func thinkingOff(o object) bool {
	var effort string
	if o.get("reasoning_effort", &effort) == nil && effort == "none" {
		return true
	}
	var t struct {
		Type string `json:"type"`
	}
	return o.get("thinking", &t) == nil && t.Type == "disabled"
}

func location(l *loom.Location) map[string]any {
	m := map[string]any{"type": "approximate"}
	for k, v := range map[string]string{"country": l.Country, "region": l.Region, "city": l.City, "timezone": l.Timezone} {
		if v != "" {
			m[k] = v
		}
	}
	return m
}
