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

	"github.com/luminyra/codec/toml"

	"github.com/luminyra/weir/internal/adapter/cloud"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

//go:embed presets.toml
var presetData []byte

// Auth is how a credential is sent to an anthropic endpoint.
type Auth = upstream.Auth

// The auth styles.
const (
	AuthXAPIKey = upstream.AuthXAPIKey
	AuthBoth    = upstream.AuthBoth
)

// Preset is a built-in provider template.
type Preset = upstream.Preset

var presets = mustPresets()

func mustPresets() []Preset {
	var file struct {
		Presets []Preset `toml:"presets"`
	}
	if err := toml.Unmarshal(presetData, &file); err != nil {
		panic("provider: presets.toml: " + err.Error())
	}
	return file.Presets
}

// Presets returns the built-in presets.
func Presets() []Preset { return slices.Clone(presets) }

// Resolver resolves provider endpoints and lists the presets for the
// application services.
type Resolver struct{}

// Endpoints returns the base URL of each of p's endpoints by dialect.
func (Resolver) Endpoints(p *upstream.Provider) (map[string]string, error) {
	eps, err := Endpoints(p)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(eps))
	for d, e := range eps {
		out[d] = e.Base
	}
	return out, nil
}

// Presets lists the built-in provider templates.
func (Resolver) Presets() []Preset { return Presets() }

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
type Op = upstream.Op

// The operations.
const (
	OpGenerate    = upstream.OpGenerate
	OpCountTokens = upstream.OpCountTokens
	OpModels      = upstream.OpModels
	OpEmbed       = upstream.OpEmbed
	OpRerank      = upstream.OpRerank
	OpTranscribe  = upstream.OpTranscribe
	OpTranslate   = upstream.OpTranslate
	OpSpeech      = upstream.OpSpeech
	OpDecide      = upstream.OpDecide
	OpImage       = upstream.OpImage
)

// Endpoint is one dialect of a provider.
type Endpoint = upstream.Endpoint

// The Anthropic API versions that Vertex AI and Bedrock take in the body.
const (
	VertexAnthropicVersion  = "vertex-2023-10-16"
	BedrockAnthropicVersion = "bedrock-2023-05-31"
)

// URL returns the URL of an operation at e, or "" when the endpoint
// cannot do it. model matters for Gemini and the cloud platforms, whose
// URLs name it; stream selects their streaming method.
func URL(e Endpoint, op Op, model string, stream bool) string {
	switch {
	case e.Dialect == upstream.EndpointRerank:
		if op == OpRerank {
			return e.Base + "/rerank"
		}
		return ""
	case e.Dialect == upstream.EndpointDecisions:
		if op == OpDecide && e.Platform == "" {
			return e.Base + "/decisions"
		}
		return ""
	case op == OpRerank, op == OpDecide, (op == OpEmbed || op.Audio()) && e.Dialect != upstream.DialectOpenAI:
		return ""
	case op.Image() && (e.Dialect != upstream.DialectOpenAI || e.ImagePath(op) == ""):
		return ""
	}
	switch e.Platform {
	case upstream.PlatformVertex:
		return vertexURL(e, op, model, stream)
	case upstream.PlatformBedrock:
		return bedrockURL(e, op, model, stream)
	case upstream.PlatformAzure:
		return azureURL(e, op, model)
	}
	switch e.Dialect {
	case upstream.DialectOpenAI:
		switch op {
		case OpModels:
			return e.Base + "/models"
		case OpEmbed:
			return e.Base + "/embeddings"
		}
		if e.Transcription == upstream.TranscribeDashScope {
			switch op {
			case OpTranscribe:
				return upstream.DashScopeURL(e.Base, "multimodal-generation")
			case OpTranslate:
				return ""
			}
		}
		if op.Audio() {
			return e.Base + op.AudioPath()
		}
		if op.Image() {
			return e.Base + e.ImagePath(op)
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
func vertexURL(e Endpoint, op Op, model string, stream bool) string {
	if op == OpEmbed || op.Audio() || op.Image() {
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
func bedrockURL(e Endpoint, op Op, model string, stream bool) string {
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
func azureURL(e Endpoint, op Op, model string) string {
	if e.APIVersion == "" {
		switch {
		case op == OpModels:
			return e.Base + "/v1/models"
		case op == OpEmbed:
			return e.Base + "/v1/embeddings"
		case op.Audio():
			return e.Base + "/v1" + op.AudioPath()
		case op.Image():
			return e.Base + "/v1" + e.ImagePath(op)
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
	case op.Audio():
		return e.Base + "/deployments/" + url.PathEscape(model) + op.AudioPath() + q
	case op.Image():
		return e.Base + "/deployments/" + url.PathEscape(model) + e.ImagePath(op) + q
	case e.Dialect == upstream.DialectResponses:
		return e.Base + "/responses" + q
	}
	return e.Base + "/deployments/" + url.PathEscape(model) + "/chat/completions" + q
}

// Shape adapts a translated request body to e's platform. Vertex
// AI and Bedrock take the Anthropic version and beta flags in the body and
// the model in the URL; Vertex AI counts Gemini tokens from a bare
// request. beta is the client's Anthropic-Beta header.
func Shape(e Endpoint, op Op, body []byte, beta []string) ([]byte, error) {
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

// Authorize sets a static credential for e on an upstream request's
// headers. The cloud platforms' signed and token credentials are
// [Wire.Authorize]'s to set.
func Authorize(e Endpoint, h http.Header, credential string) {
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
	if p.Preset == upstream.PresetCodex || upstream.BrowserLinked(p.Preset) {
		if len(p.Endpoints) != 0 || len(p.Options) != 0 || len(p.Headers) != 0 || p.Proxy != "" || p.ProxyID != nil || p.Quota != nil {
			return nil, domain.Invalid("preset", "this preset requires its fixed endpoint without provider overrides")
		}
		if p.Credential != "" || (p.Preset == upstream.PresetCodex && len(p.Credentials) != 0) {
			return nil, domain.Invalid("credential", "Codex uses the caller's ChatGPT sign-in")
		}
		preset, _ := LookupPreset(p.Preset)
		if p.Preset == upstream.PresetClaude {
			return map[string]Endpoint{upstream.DialectAnthropic: {Dialect: upstream.DialectAnthropic, Base: preset.Endpoints[upstream.DialectAnthropic]}}, nil
		}
		return map[string]Endpoint{upstream.DialectResponses: {Dialect: upstream.DialectResponses, Base: preset.Endpoints[upstream.DialectResponses]}}, nil
	}
	if p.Preset == upstream.PresetGrok && p.Credential != "" {
		return nil, domain.Invalid("credential", "link a Grok account by device authorization")
	}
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
	images := preset.Images
	if p.Preset == "" || p.Preset == upstream.PresetCompatible {
		// weir cannot know what a server of the admin's own offers.
		images = []string{upstream.ImageGenerations, upstream.ImageEdits, upstream.ImageEditsJSON}
	}
	add := func(dialect, base string) {
		base, err := fill(strings.TrimRight(base, "/"), opts)
		if err != nil {
			problem = err
			return
		}
		transcription := preset.Transcription
		if transcription == upstream.TranscribeDashScope && (platform != "" || !upstream.IsDashScope(base)) {
			transcription = "" // another server, such as an OpenAI-compatible relay
		}
		out[dialect] = Endpoint{
			Dialect: dialect, Base: base, Auth: auth, Platform: platform,
			Region: opts["region"], APIVersion: opts["api_version"],
			Compat:    dialect == upstream.DialectOpenAI && p.Preset != "openai" && platform != upstream.PlatformAzure,
			WebSearch: preset.WebSearch[dialect], Passthrough: preset.Passthrough, Images: images,
			Transcription: transcription,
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
