package upstream

import (
	"encoding/json/v2"
	"time"
	"uuid"
)

const PresetChatGPT = "chatgpt-plan"
const PresetClaude = "claude-oauth"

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
