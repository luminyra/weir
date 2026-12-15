// Package provider knows how to reach upstream providers: the built-in
// presets, the URL of each operation in each dialect, and how a credential
// is sent.
package provider

import (
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/codec/yaml"
	"github.com/luminyra/weir/internal/adapter/cloud"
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
	ID   string `yaml:"id" json:"id"`
	Name string `yaml:"name" json:"name"`
	Auth Auth   `yaml:"auth" json:"auth,omitempty"`
	// Platform is the cloud platform, such as "vertex", whose URLs, body
	// and authentication differ from the vendor's own API.
	Platform string `yaml:"platform" json:"platform,omitempty"`
	// Endpoints are the base URLs by dialect. They may hold placeholders
	// that the provider's options fill: {region}, {project},
	// {resource} and {vertex_host}.
	Endpoints map[string]string `yaml:"endpoints" json:"endpoints,omitempty"`
	// Options lists the options the preset needs.
	Options []string `yaml:"options" json:"options,omitempty"`
	// Quota names the reader of the vendor's balance endpoint, which
	// providers of the preset use unless they set their own quota.
	Quota string `yaml:"quota" json:"quota,omitempty"`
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
	// OpEmbed is OpenAI's /embeddings, at an openai endpoint.
	OpEmbed
	// OpRerank is /rerank, at a rerank endpoint.
	OpRerank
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
	// Platform is the cloud platform, empty for a vendor's own API.
	Platform string
	// Region is the platform region, which Bedrock signs requests for.
	Region string
	// APIVersion is the Azure OpenAI api-version; empty uses the v1 API.
	APIVersion string
}

// The Anthropic API versions that Vertex AI and Bedrock take in the body.
const (
	VertexAnthropicVersion  = "vertex-2023-10-16"
	BedrockAnthropicVersion = "bedrock-2023-05-31"
)

// URL returns the URL of an operation, or "" when the endpoint cannot do
// it. model matters for Gemini and the cloud platforms, whose URLs name
// it; stream selects their streaming method.
func (e Endpoint) URL(op Op, model string, stream bool) string {
	switch {
	case e.Dialect == upstream.EndpointRerank:
		if op == OpRerank {
			return e.Base + "/rerank"
		}
		return ""
	case op == OpRerank, op == OpEmbed && e.Dialect != upstream.DialectOpenAI:
		return ""
	}
	switch e.Platform {
	case upstream.PlatformVertex:
		return e.vertexURL(op, model, stream)
	case upstream.PlatformBedrock:
		return e.bedrockURL(op, model, stream)
	case upstream.PlatformAzure:
		return e.azureURL(op, model)
	}
	switch e.Dialect {
	case upstream.DialectOpenAI:
		switch op {
		case OpModels:
			return e.Base + "/models"
		case OpEmbed:
			return e.Base + "/embeddings"
		}
		return e.Base + "/chat/completions"
	case upstream.DialectResponses:
		switch op {
		case OpModels:
			return e.Base + "/models"
		case OpCountTokens:
			return e.Base + "/responses/input_tokens"
		}
		return e.Base + "/responses"
	case upstream.DialectAnthropic:
		switch op {
		case OpModels:
			return e.Base + "/v1/models"
		case OpCountTokens:
			return e.Base + "/v1/messages/count_tokens"
		}
		return e.Base + "/v1/messages"
	case upstream.DialectGemini:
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

// vertexURL serves Vertex AI's publisher models, whose base ends in
// /publishers/anthropic or /publishers/google.
func (e Endpoint) vertexURL(op Op, model string, stream bool) string {
	if op == OpEmbed {
		return ""
	}
	m := e.Base + "/models/" + url.PathEscape(model)
	switch e.Dialect {
	case upstream.DialectAnthropic:
		switch {
		case op == OpModels:
			return ""
		case op == OpCountTokens:
			return e.Base + "/models/count-tokens:rawPredict"
		case stream:
			return m + ":streamRawPredict"
		}
		return m + ":rawPredict"
	case upstream.DialectGemini:
		switch {
		case op == OpModels:
			return ""
		case op == OpCountTokens:
			return m + ":countTokens"
		case stream:
			return m + ":streamGenerateContent?alt=sse"
		}
		return m + ":generateContent"
	}
	return ""
}

// bedrockURL serves Bedrock's InvokeModel API, which speaks the Anthropic
// Messages body.
func (e Endpoint) bedrockURL(op Op, model string, stream bool) string {
	if e.Dialect != upstream.DialectAnthropic || op != OpGenerate {
		return ""
	}
	// The AWS SDKs escape the colon of a model version too.
	m := e.Base + "/model/" + strings.ReplaceAll(url.PathEscape(model), ":", "%3A")
	if stream {
		return m + "/invoke-with-response-stream"
	}
	return m + "/invoke"
}

// azureURL serves Azure OpenAI: with an api-version, the deployment URLs,
// where the model is the deployment name; without one, the v1 API.
func (e Endpoint) azureURL(op Op, model string) string {
	if e.APIVersion == "" {
		switch {
		case op == OpModels:
			return e.Base + "/v1/models"
		case op == OpEmbed:
			return e.Base + "/v1/embeddings"
		case e.Dialect == upstream.DialectResponses && op == OpCountTokens:
			return ""
		case e.Dialect == upstream.DialectResponses:
			return e.Base + "/v1/responses"
		case op == OpCountTokens:
			return ""
		}
		return e.Base + "/v1/chat/completions"
	}
	q := "?api-version=" + url.QueryEscape(e.APIVersion)
	switch {
	case op == OpModels:
		return e.Base + "/models" + q
	case op == OpCountTokens:
		return ""
	case op == OpEmbed:
		return e.Base + "/deployments/" + url.PathEscape(model) + "/embeddings" + q
	case e.Dialect == upstream.DialectResponses:
		return e.Base + "/responses" + q
	}
	return e.Base + "/deployments/" + url.PathEscape(model) + "/chat/completions" + q
}

// Shape adapts a translated request body to the endpoint's platform. Vertex
// AI and Bedrock take the Anthropic version and beta flags in the body and
// the model in the URL; Vertex AI counts Gemini tokens from a bare
// request. beta is the client's Anthropic-Beta header.
func (e Endpoint) Shape(op Op, body []byte, beta []string) ([]byte, error) {
	if e.Platform != upstream.PlatformVertex && e.Platform != upstream.PlatformBedrock {
		return body, nil
	}
	if e.Dialect != upstream.DialectAnthropic {
		return body, nil
	}
	var m map[string]jsontext.Value
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if op == OpGenerate {
		delete(m, "model")
		version := VertexAnthropicVersion
		if e.Platform == upstream.PlatformBedrock {
			version = BedrockAnthropicVersion
			delete(m, "stream") // the URL says it
		}
		m["anthropic_version"], _ = json.Marshal(version)
	}
	var flags []string
	for _, v := range beta {
		for f := range strings.SplitSeq(v, ",") {
			if f = strings.TrimSpace(f); f != "" && !slices.Contains(flags, f) {
				flags = append(flags, f)
			}
		}
	}
	if len(flags) > 0 {
		m["anthropic_beta"], _ = json.Marshal(flags)
	}
	return json.Marshal(m, json.Deterministic(true))
}

// Authorize sets a static credential on an upstream request. The cloud
// platforms' signed and token credentials are the gateway's to set.
func (e Endpoint) Authorize(h http.Header, credential string) {
	if credential == "" {
		return
	}
	if e.Platform == upstream.PlatformAzure {
		h.Set("Api-Key", credential)
		return
	}
	switch e.Dialect {
	case upstream.DialectAnthropic:
		h.Set("X-Api-Key", credential)
		if e.Auth == AuthBoth {
			h.Set("Authorization", "Bearer "+credential)
		}
	case upstream.DialectGemini:
		h.Set("X-Goog-Api-Key", credential)
	default:
		h.Set("Authorization", "Bearer "+credential)
	}
}

// Endpoints resolves the endpoints of p: its preset's, overridden by its
// own. It fails for an unknown preset or a provider with no endpoint.
func Endpoints(p *upstream.Provider) (map[string]Endpoint, error) {
	var preset Preset
	if p.Preset != "" {
		var ok bool
		if preset, ok = LookupPreset(p.Preset); !ok {
			return nil, domain.Invalid("preset", fmt.Sprintf("unknown preset %q", p.Preset))
		}
	}
	auth := preset.Auth
	if auth == "" {
		auth = AuthXAPIKey
		if p.Preset == "" {
			auth = AuthBoth
		}
	}
	platform := preset.Platform
	if v := p.Options["platform"]; v != "" {
		platform = v
	}
	opts := options(p, platform)
	out := map[string]Endpoint{}
	var problem error
	add := func(dialect, base string) {
		base, err := fill(strings.TrimRight(base, "/"), opts)
		if err != nil {
			problem = err
			return
		}
		out[dialect] = Endpoint{
			Dialect: dialect, Base: base, Auth: auth, Platform: platform,
			Region: opts["region"], APIVersion: opts["api_version"],
			Compat: dialect == upstream.DialectOpenAI && p.Preset != "openai" && platform != upstream.PlatformAzure,
		}
	}
	for d, base := range preset.Endpoints {
		if _, own := p.Endpoints[d]; !own {
			add(d, base)
		}
	}
	for d, base := range p.Endpoints {
		add(d, base)
	}
	if problem != nil {
		return nil, problem
	}
	if len(out) == 0 {
		return nil, domain.Invalid("endpoints", "the provider has no endpoint; set one, such as endpoints.openai")
	}
	if err := supported(platform, out); err != nil {
		return nil, err
	}
	if platform == upstream.PlatformBedrock && opts["region"] == "" {
		return nil, domain.Invalid("options.region", "Bedrock needs options.region, such as us-east-1")
	}
	return out, nil
}

// options returns p's options with the platform's defaults: Vertex AI's
// global region and the project of its first service account key.
func options(p *upstream.Provider, platform string) map[string]string {
	opts := map[string]string{}
	maps.Copy(opts, p.Options)
	if platform == upstream.PlatformVertex {
		if opts["region"] == "" {
			opts["region"] = "global"
		}
		if opts["project"] == "" {
			if sa, err := cloud.ParseServiceAccount([]byte(p.FirstSecret())); err == nil {
				opts["project"] = sa.ProjectID
			}
		}
		opts["vertex_host"] = "aiplatform.googleapis.com"
		if opts["region"] != "global" {
			opts["vertex_host"] = opts["region"] + "-aiplatform.googleapis.com"
		}
	}
	return opts
}

// fill replaces the placeholders of a base URL.
func fill(base string, opts map[string]string) (string, error) {
	for {
		i := strings.IndexByte(base, '{')
		if i < 0 {
			return base, nil
		}
		j := strings.IndexByte(base[i:], '}')
		if j < 0 {
			return "", domain.Invalid("endpoints", "unclosed { in "+base)
		}
		key := base[i+1 : i+j]
		v := opts[key]
		if v == "" {
			return "", domain.Invalid("options."+key, "the provider needs options."+key)
		}
		base = base[:i] + v + base[i+j+1:]
	}
}

// platformDialects are the dialects each platform serves.
var platformDialects = map[string][]string{
	upstream.PlatformVertex:  {upstream.DialectAnthropic, upstream.DialectGemini},
	upstream.PlatformBedrock: {upstream.DialectAnthropic},
	upstream.PlatformAzure:   {upstream.DialectOpenAI, upstream.DialectResponses},
}

func supported(platform string, eps map[string]Endpoint) error {
	if platform == "" {
		return nil
	}
	for d := range eps {
		if !slices.Contains(platformDialects[platform], d) {
			return domain.Invalid("endpoints."+d, platform+" serves only the "+strings.Join(platformDialects[platform], " and ")+" dialects")
		}
	}
	return nil
}

// preference orders the upstream dialects to try for a client dialect:
// its own first, then the ones that lose least in translation.
var preference = map[string][]string{
	upstream.DialectOpenAI:    {upstream.DialectOpenAI, upstream.DialectResponses, upstream.DialectAnthropic, upstream.DialectGemini},
	upstream.DialectResponses: {upstream.DialectResponses, upstream.DialectOpenAI, upstream.DialectAnthropic, upstream.DialectGemini},
	upstream.DialectAnthropic: {upstream.DialectAnthropic, upstream.DialectResponses, upstream.DialectOpenAI, upstream.DialectGemini},
	upstream.DialectGemini:    {upstream.DialectGemini, upstream.DialectOpenAI, upstream.DialectResponses, upstream.DialectAnthropic},
}

// Choose picks the endpoint to send a client dialect's request to. A
// stateful request, such as a Responses request with
// previous_response_id, needs the client's own dialect.
func Choose(endpoints map[string]Endpoint, client, model string, stateful bool) (Endpoint, bool) {
	if stateful {
		e, ok := endpoints[client]
		return e, ok && e.Serves(model)
	}
	for _, d := range preference[client] {
		if e, ok := endpoints[d]; ok && e.Serves(model) {
			return e, true
		}
	}
	return Endpoint{}, false
}

// Serves reports whether the endpoint can serve a model. Vertex AI serves
// each publisher's models from its own endpoint: Claude from Anthropic's,
// the rest from Google's.
func (e Endpoint) Serves(model string) bool {
	if e.Platform != upstream.PlatformVertex {
		return true
	}
	claude := strings.HasPrefix(strings.ToLower(model), "claude")
	return claude == (e.Dialect == upstream.DialectAnthropic)
}
