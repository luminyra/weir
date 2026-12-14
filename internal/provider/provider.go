// Package provider knows how to reach upstream providers: the built-in
// presets, the URL of each operation in each dialect, and how a credential
// is sent.
package provider

import (
	_ "embed"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/luminyra/codec/yaml"
	"github.com/luminyra/weir/internal/core"
)

//go:embed presets.yaml
var presetData []byte

// Auth is how a credential is sent to an anthropic endpoint.
type Auth string

// The auth styles.
const (
	AuthXAPIKey Auth = "x-api-key"
	AuthBoth    Auth = "both"
)

// Preset is a built-in provider template.
type Preset struct {
	ID        string            `yaml:"id" json:"id"`
	Name      string            `yaml:"name" json:"name"`
	Auth      Auth              `yaml:"auth" json:"auth,omitempty"`
	Endpoints map[string]string `yaml:"endpoints" json:"endpoints,omitempty"`
}

var presets = mustPresets()

func mustPresets() []Preset {
	var list []Preset
	if err := yaml.Unmarshal(presetData, &list); err != nil {
		panic("provider: presets.yaml: " + err.Error())
	}
	return list
}

// Presets returns the built-in presets.
func Presets() []Preset { return slices.Clone(presets) }

// LookupPreset returns the preset with an ID.
func LookupPreset(id string) (Preset, bool) {
	for _, p := range presets {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// Op is an upstream operation.
type Op uint8

// The operations.
const (
	OpGenerate Op = iota
	OpCountTokens
	OpModels
)

// Endpoint is one dialect of a provider.
type Endpoint struct {
	// Dialect is the dialect's name, such as "anthropic".
	Dialect string
	// Base is the base URL, without a trailing slash.
	Base string
	// Compat marks an OpenAI Chat endpoint of a provider other than
	// OpenAI, whose conventions differ slightly.
	Compat bool
	// Auth is how an anthropic endpoint takes the credential.
	Auth Auth
}

// URL returns the URL of an operation. model matters for Gemini, whose
// URLs name it; stream selects Gemini's streaming method.
func (e Endpoint) URL(op Op, model string, stream bool) string {
	switch e.Dialect {
	case core.DialectOpenAI:
		if op == OpModels {
			return e.Base + "/models"
		}
		return e.Base + "/chat/completions"
	case core.DialectResponses:
		switch op {
		case OpModels:
			return e.Base + "/models"
		case OpCountTokens:
			return e.Base + "/responses/input_tokens"
		}
		return e.Base + "/responses"
	case core.DialectAnthropic:
		switch op {
		case OpModels:
			return e.Base + "/v1/models"
		case OpCountTokens:
			return e.Base + "/v1/messages/count_tokens"
		}
		return e.Base + "/v1/messages"
	case core.DialectGemini:
		switch {
		case op == OpModels:
			return e.Base + "/models"
		case op == OpCountTokens:
			return e.Base + "/models/" + url.PathEscape(model) + ":countTokens"
		case stream:
			return e.Base + "/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
		}
		return e.Base + "/models/" + url.PathEscape(model) + ":generateContent"
	}
	return e.Base
}

// Authorize sets the credential on an upstream request.
func (e Endpoint) Authorize(h http.Header, credential string) {
	if credential == "" {
		return
	}
	switch e.Dialect {
	case core.DialectAnthropic:
		h.Set("X-Api-Key", credential)
		if e.Auth == AuthBoth {
			h.Set("Authorization", "Bearer "+credential)
		}
	case core.DialectGemini:
		h.Set("X-Goog-Api-Key", credential)
	default:
		h.Set("Authorization", "Bearer "+credential)
	}
}

// Endpoints resolves the endpoints of p: its preset's, overridden by its
// own. It fails for an unknown preset or a provider with no endpoint.
func Endpoints(p *core.Provider) (map[string]Endpoint, error) {
	var preset Preset
	if p.Preset != "" {
		var ok bool
		if preset, ok = LookupPreset(p.Preset); !ok {
			return nil, core.Invalid("preset", fmt.Sprintf("unknown preset %q", p.Preset))
		}
	}
	auth := preset.Auth
	if auth == "" {
		auth = AuthXAPIKey
		if p.Preset == "" {
			auth = AuthBoth
		}
	}
	out := map[string]Endpoint{}
	add := func(dialect, base string) {
		base = strings.TrimRight(base, "/")
		out[dialect] = Endpoint{
			Dialect: dialect, Base: base, Auth: auth,
			Compat: dialect == core.DialectOpenAI && p.Preset != "openai",
		}
	}
	for d, base := range preset.Endpoints {
		add(d, base)
	}
	for d, base := range p.Endpoints {
		add(d, base)
	}
	if len(out) == 0 {
		return nil, core.Invalid("endpoints", "the provider has no endpoint; set one, such as endpoints.openai")
	}
	return out, nil
}

// preference orders the upstream dialects to try for a client dialect:
// its own first, then the ones that lose least in translation.
var preference = map[string][]string{
	core.DialectOpenAI:    {core.DialectOpenAI, core.DialectResponses, core.DialectAnthropic, core.DialectGemini},
	core.DialectResponses: {core.DialectResponses, core.DialectOpenAI, core.DialectAnthropic, core.DialectGemini},
	core.DialectAnthropic: {core.DialectAnthropic, core.DialectResponses, core.DialectOpenAI, core.DialectGemini},
	core.DialectGemini:    {core.DialectGemini, core.DialectOpenAI, core.DialectResponses, core.DialectAnthropic},
}

// Choose picks the endpoint to send a client dialect's request to. A
// stateful request, such as a Responses request with
// previous_response_id, needs the client's own dialect.
func Choose(endpoints map[string]Endpoint, client string, stateful bool) (Endpoint, bool) {
	if stateful {
		e, ok := endpoints[client]
		return e, ok
	}
	for _, d := range preference[client] {
		if e, ok := endpoints[d]; ok {
			return e, true
		}
	}
	return Endpoint{}, false
}
