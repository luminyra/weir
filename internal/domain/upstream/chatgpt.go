package upstream

import (
	"encoding/json/v2"
	"time"
	"uuid"
)

const PresetChatGPT = "chatgpt-plan"

// ChatGPTGrant is held only inside a sealed credential secret.
type ChatGPTGrant struct {
	Owner    uuid.UUID `json:"owner"`
	ClientID string    `json:"client_id"`
	Subject  string    `json:"subject"`
	Access   string    `json:"access"`
	Refresh  string    `json:"refresh"`
	Expires  time.Time `json:"expires"`
}

func ParseChatGPTGrant(secret string) (ChatGPTGrant, bool) {
	var g ChatGPTGrant
	err := json.Unmarshal([]byte(secret), &g)
	return g, err == nil && g.Owner != (uuid.UUID{}) && g.ClientID != "" && g.Subject != "" && g.Access != "" && g.Refresh != ""
}
