package upstream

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
