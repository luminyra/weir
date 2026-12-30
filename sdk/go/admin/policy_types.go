package admin

import (
	"time"
)

type Alert struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Format    string    `json:"format"`
	Events    []string  `json:"events,omitzero"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	HasSecret bool      `json:"has_secret"`
}

type AlertTestResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

type Policy struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Disabled      bool              `json:"disabled"`
	CheckRequest  bool              `json:"check_request"`
	CheckResponse bool              `json:"check_response"`
	WordLists     []WordList        `json:"word_lists"`
	Detectors     map[string]string `json:"detectors"`
	Moderation    string            `json:"moderation"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

type WordList struct {
	Name       string   `json:"name"`
	Action     string   `json:"action"`
	Words      []string `json:"words"`
	Allow      []string `json:"allow,omitzero"`
	WholeWords bool     `json:"whole_words"`
}

type Finding struct {
	Policy string `json:"policy"`
	Rule   string `json:"rule"`
	Stage  string `json:"stage"`
	Action string `json:"action"`
	Count  int    `json:"count"`
}

type PolicyTestResult struct {
	Blocked  bool      `json:"blocked"`
	Text     string    `json:"text"`
	Findings []Finding `json:"findings"`
}

type CreateAlertRequest struct {
	Name    string   `json:"name,omitzero"`
	URL     string   `json:"url,omitzero"`
	Format  string   `json:"format,omitzero"`
	Secret  string   `json:"secret,omitzero"`
	Events  []string `json:"events,omitzero"`
	Enabled bool     `json:"enabled,omitzero"`
}

type AlertPatch struct {
	Name    *string  `json:"name,omitzero"`
	URL     *string  `json:"url,omitzero"`
	Format  *string  `json:"format,omitzero"`
	Secret  *string  `json:"secret,omitzero"`
	Events  []string `json:"events,omitzero"`
	Enabled *bool    `json:"enabled,omitzero"`
}

type CreatePolicyRequest struct {
	Name          string            `json:"name,omitzero"`
	Description   string            `json:"description,omitzero"`
	Disabled      bool              `json:"disabled,omitzero"`
	CheckRequest  *bool             `json:"check_request,omitzero"`
	CheckResponse *bool             `json:"check_response,omitzero"`
	WordLists     []WordList        `json:"word_lists,omitzero"`
	Detectors     map[string]string `json:"detectors,omitzero"`
	Moderation    string            `json:"moderation,omitzero"`
}

type PolicyPatch struct {
	Name          *string           `json:"name,omitzero"`
	Description   *string           `json:"description,omitzero"`
	Disabled      *bool             `json:"disabled,omitzero"`
	CheckRequest  *bool             `json:"check_request,omitzero"`
	CheckResponse *bool             `json:"check_response,omitzero"`
	WordLists     []WordList        `json:"word_lists,omitzero"`
	Detectors     map[string]string `json:"detectors,omitzero"`
	Moderation    *string           `json:"moderation,omitzero"`
}

// SavedAlert may include a one-time signing secret. Never log it.
type SavedAlert struct {
	Endpoint Alert  `json:"endpoint"`
	Secret   string `json:"secret"`
}

type PolicyTest struct {
	Text string `json:"text"`
}
