package upstream

import (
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
	// endpoint.
	OpTranscribe
	// OpTranslate is OpenAI's /audio/translations, at an openai endpoint.
	OpTranslate
	// OpSpeech is OpenAI's /audio/speech, at an openai endpoint.
	OpSpeech
	// OpDecide is OpenAI's /decisions, at a decisions endpoint.
	OpDecide
)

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
