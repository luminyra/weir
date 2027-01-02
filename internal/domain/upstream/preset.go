package upstream

// Codex uses the developer's ChatGPT credential supplied by the Codex client.
const (
	PresetCodex = "codex"
	// PresetCompatible is any OpenAI-compatible server, whose endpoint
	// the provider names.
	PresetCompatible = "openai-compatible"
	// The vendors whose max_tokens may leave out reasoning, see [LimitsAnswer].
	PresetVolcengine  = "volcengine"
	PresetBailian     = "bailian"
	PresetSiliconFlow = "siliconflow"
	CodexBase         = "https://chatgpt.com/backend-api/codex"
)

// Auth is how a credential is sent to an anthropic endpoint.
type Auth string

// The auth styles.
const (
	AuthXAPIKey Auth = "x-api-key"
	AuthBoth    Auth = "both"
)

// Preset is a built-in provider template.
type Preset struct {
	ID   string `toml:"id" json:"id"`
	Name string `toml:"name" json:"name"`
	Auth Auth   `toml:"auth" json:"auth,omitempty"`
	// Platform is the cloud platform, such as "vertex", whose URLs, body
	// and authentication differ from the vendor's own API.
	Platform string `toml:"platform" json:"platform,omitempty"`
	// Endpoints are the base URLs by dialect. They may hold placeholders
	// that the provider's options fill: {region}, {project},
	// {resource} and {vertex_host}.
	Endpoints map[string]string `toml:"endpoints" json:"endpoints,omitempty"`
	// Options lists the options the preset needs.
	Options []string `toml:"options" json:"options,omitempty"`
	// Quota names the reader of the vendor's balance endpoint, which
	// providers of the preset use unless they set their own quota.
	Quota string `toml:"quota" json:"quota,omitempty"`
	// WebSearch names the web search adapter of each endpoint dialect
	// that searches natively, such as {"openai": "zhipu"}.
	WebSearch map[string]string `toml:"web_search" json:"web_search,omitempty"`
	// Passthrough names the vendor's own top-level request members, such
	// as Ark's "thinking", that its endpoints accept beyond the standard
	// API. A request weir translates to another dialect for the provider
	// keeps them as the client sent them; others such members are
	// dropped. A same-dialect request passes through whole anyway.
	Passthrough []string `toml:"passthrough" json:"passthrough,omitempty"`
	// Images names the image APIs the vendor documents at its openai
	// endpoint: "generations", "edits" (a multipart form) and
	// "edits-json".
	Images []string `toml:"images" json:"images,omitempty"`
	// Transcription names the vendor's own speech recognition API, such
	// as "dashscope", where its openai endpoint lacks OpenAI's.
	Transcription string `toml:"transcription" json:"transcription,omitempty"`
}
