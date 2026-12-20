package upstream

import (
	"encoding/json/v2"

	"github.com/luminyra/weir/internal/domain"
	"time"
	"uuid"
)

const PresetChatGPT = "chatgpt-plan"
const PresetClaude = "claude-oauth"

// PresetGrok calls a Grok subscription (SuperGrok or X Premium+) through
// the Grok CLI's chat proxy. Its credentials are shared OAuth grants that
// a member links by device authorization; any caller the provider's
// routes admit uses them, unlike the per-member grants of the
// browser-linked presets.
const PresetGrok = "grok-oauth"

// GrokHeaders are the headers the Grok CLI's chat proxy requires besides
// the access token; it refuses a request without them with 426. A
// provider's own headers override them, such as a newer
// x-grok-client-version.
var GrokHeaders = map[string]string{
	"X-XAI-Token-Auth":         "xai-grok-cli",
	"x-authenticateresponse":   "authenticate-response",
	"x-grok-client-mode":       "headless",
	"x-grok-client-version":    "1.0.67",
	"x-grok-client-identifier": "grok-shell",
}

func BrowserLinked(preset string) bool { return preset == PresetChatGPT || preset == PresetClaude }

// Existing ChatGPT grants predate the preset field.
func (g OAuthGrant) ProviderPreset() string {
	if g.Preset == "" {
		return PresetChatGPT
	}
	return g.Preset
}

// OAuthGrant is held only inside a sealed credential secret.
type OAuthGrant struct {
	Preset   string    `json:"preset,omitempty"`
	Owner    uuid.UUID `json:"owner"`
	ClientID string    `json:"client_id"`
	Subject  string    `json:"subject"`
	Access   string    `json:"access"`
	Refresh  string    `json:"refresh"`
	Expires  time.Time `json:"expires"`
}

func ParseOAuthGrant(secret string) (OAuthGrant, bool) {
	var g OAuthGrant
	err := json.Unmarshal([]byte(secret), &g)
	return g, err == nil && g.Owner != (uuid.UUID{}) && g.ClientID != "" && g.Subject != "" && g.Access != "" && g.Refresh != ""
}

// DeviceAuthorization is a started OAuth device authorization: the member
// opens URL, or VerificationURI and enters UserCode, approves, and then
// completes it.
type DeviceAuthorization struct {
	URL             string `json:"verification_uri_complete"`
	VerificationURI string `json:"verification_uri"`
	UserCode        string `json:"user_code"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// ErrAuthorizationPending is a device authorization the member has not
// approved yet; completing it again later may succeed.
var ErrAuthorizationPending = domain.Invalid("oauth", "authorization pending: approve the sign-in in the browser, then complete again")
