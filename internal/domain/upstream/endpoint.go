package upstream

import (
	"slices"
	"strings"
)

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
	// OpTranscribe is OpenAI's /audio/transcriptions, at an openai
	// endpoint, or the API its Transcription names.
	OpTranscribe
	// OpTranslate is OpenAI's /audio/translations, at an openai endpoint.
	OpTranslate
	// OpSpeech is OpenAI's /audio/speech, at an openai endpoint.
	OpSpeech
	// OpDecide is OpenAI's /decisions, at a decisions endpoint.
	OpDecide
	// OpImage is OpenAI's /images/generations, at an openai endpoint.
	OpImage
	// OpImageEdit is OpenAI's /images/edits with a multipart form, at an
	// openai endpoint.
	OpImageEdit
	// OpImageEditJSON is /images/edits with a JSON body.
	OpImageEditJSON
)

// The image APIs a vendor's openai endpoint may offer, as presets name
// them.
const (
	ImageGenerations = "generations"
	ImageEdits       = "edits"
	ImageEditsJSON   = "edits-json"
)

// TranscribeDashScope names DashScope's own speech recognition, which
// Bailian offers instead of OpenAI's audio APIs: a JSON request to its
// multimodal-generation API with the audio in base64.
const TranscribeDashScope = "dashscope"

// DashScopeURL returns the URL of a native DashScope generation API, such
// as "multimodal-generation", on the host of a provider's base URL.
func DashScopeURL(base, api string) string {
	host, _ := dashScopeHost(base)
	return host + "/api/v1/services/aigc/" + api + "/generation"
}

// IsDashScope reports whether a base URL has the path of DashScope's
// compatible mode or native API, rather than one of another server.
func IsDashScope(base string) bool {
	_, ok := dashScopeHost(base)
	return ok
}

func dashScopeHost(base string) (string, bool) {
	for _, path := range []string{"/compatible-mode/", "/api/v1"} {
		if host, _, ok := strings.Cut(base, path); ok {
			return host, true
		}
	}
	return base, false
}

// imageOps are the image API each operation needs, and its path under an
// OpenAI base.
var imageOps = map[Op]struct{ api, path string }{
	OpImage:         {ImageGenerations, "/images/generations"},
	OpImageEdit:     {ImageEdits, "/images/edits"},
	OpImageEditJSON: {ImageEditsJSON, "/images/edits"},
}

// Image reports whether the operation is one of the image APIs.
func (o Op) Image() bool { return imageOps[o].path != "" }

// ImagePath returns the path of an image operation under an OpenAI API
// base, or "" when the endpoint does not offer it.
func (e Endpoint) ImagePath(o Op) string {
	i, ok := imageOps[o]
	if !ok || !slices.Contains(e.Images, i.api) {
		return ""
	}
	return i.path
}

// Audio reports whether the operation is one of the audio APIs.
func (o Op) Audio() bool { return o == OpTranscribe || o == OpTranslate || o == OpSpeech }

// audioPaths are the paths of the audio operations under an OpenAI base.
var audioPaths = map[Op]string{OpTranscribe: "/audio/transcriptions", OpTranslate: "/audio/translations", OpSpeech: "/audio/speech"}

// AudioPath returns the path of an audio operation under an OpenAI API
// base, such as "/audio/speech", or "".
func (o Op) AudioPath() string { return audioPaths[o] }

// Endpoint is one dialect of a provider, resolved from its preset and its
// own settings.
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
	// WebSearch names the adapter of the endpoint's native web search,
	// from the preset; empty when it has none.
	WebSearch string
	// Passthrough names the vendor members a translated request keeps,
	// from the preset.
	Passthrough []string
	// Images names the image APIs an openai endpoint offers:
	// ImageGenerations, ImageEdits and ImageEditsJSON.
	Images []string
	// Transcription names the vendor's own API that an openai endpoint
	// transcribes with, from the preset: TranscribeDashScope. Empty is
	// OpenAI's /audio/transcriptions.
	Transcription string
}

// Serves reports whether the endpoint can serve a model. Vertex AI serves
// each publisher's models from its own endpoint: Claude from Anthropic's,
// the rest from Google's.
func (e Endpoint) Serves(model string) bool {
	if e.Platform != PlatformVertex {
		return true
	}
	claude := strings.HasPrefix(strings.ToLower(model), "claude")
	return claude == (e.Dialect == DialectAnthropic)
}

// preference orders the upstream dialects to try for a client dialect:
// its own first, then the ones that lose least in translation.
var preference = map[string][]string{
	DialectOpenAI:    {DialectOpenAI, DialectResponses, DialectAnthropic, DialectGemini},
	DialectResponses: {DialectResponses, DialectOpenAI, DialectAnthropic, DialectGemini},
	DialectAnthropic: {DialectAnthropic, DialectResponses, DialectOpenAI, DialectGemini},
	DialectGemini:    {DialectGemini, DialectOpenAI, DialectResponses, DialectAnthropic},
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

// CredentialError is a credential that cannot be used before a request is
// sent, such as a service account key that Google refuses. It disables the
// credential.
type CredentialError struct{ Err error }

func (e *CredentialError) Error() string { return e.Err.Error() }
func (e *CredentialError) Unwrap() error { return e.Err }
