package admin

import (
	"encoding/json/jsontext"
	"time"

	"github.com/luminyra/toll"
)

type Route struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	Kind            string        `json:"kind"`
	Strategy        string        `json:"strategy"`
	QueueLimit      int           `json:"queue_limit"`
	QueueWaitMillis int           `json:"queue_wait_ms"`
	Sticky          bool          `json:"sticky"`
	Stickiness      string        `json:"stickiness"`
	Targets         []Target      `json:"targets"`
	Rewrite         []RewriteRule `json:"rewrite,omitzero"`
	WebSearch       string        `json:"web_search"`
	SafetyPolicy    *string       `json:"safety_policy,omitzero"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

type CreateRouteRequest struct {
	Name            string        `json:"name,omitzero"`
	Description     string        `json:"description,omitzero"`
	Kind            string        `json:"kind,omitzero"`
	Strategy        string        `json:"strategy,omitzero"`
	QueueLimit      int           `json:"queue_limit,omitzero"`
	QueueWaitMillis int           `json:"queue_wait_ms,omitzero"`
	Sticky          *bool         `json:"sticky,omitzero"`
	Stickiness      string        `json:"stickiness,omitzero"`
	Targets         []Target      `json:"targets,omitzero"`
	Rewrite         []RewriteRule `json:"rewrite,omitzero"`
	WebSearch       string        `json:"web_search,omitzero"`
	SafetyPolicy    *string       `json:"safety_policy,omitzero"`
}

type RoutePatch struct {
	Name            *string          `json:"name,omitzero"`
	Description     *string          `json:"description,omitzero"`
	Kind            *string          `json:"kind,omitzero"`
	Strategy        *string          `json:"strategy,omitzero"`
	QueueLimit      *int             `json:"queue_limit,omitzero"`
	QueueWaitMillis *int             `json:"queue_wait_ms,omitzero"`
	Sticky          *bool            `json:"sticky,omitzero"`
	Stickiness      *string          `json:"stickiness,omitzero"`
	Targets         []Target         `json:"targets,omitzero"`
	Rewrite         []RewriteRule    `json:"rewrite,omitzero"`
	WebSearch       *string          `json:"web_search,omitzero"`
	SafetyPolicy    Nullable[string] `json:"safety_policy,omitzero"`
}

type Target struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Route    string `json:"route"`
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
}

type RewriteRule struct {
	Models    []string                  `json:"models,omitzero"`
	Dialects  []string                  `json:"dialects,omitzero"`
	Set       map[string]jsontext.Value `json:"set,omitzero"`
	Default   map[string]jsontext.Value `json:"default,omitzero"`
	Remove    []string                  `json:"remove,omitzero"`
	Cap       map[string]float64        `json:"cap,omitzero"`
	Headers   map[string]string         `json:"headers,omitzero"`
	AutoCache *bool                     `json:"auto_cache,omitzero"`
}

type Model struct {
	Name            string      `json:"name"`
	Price           *toll.Price `json:"price,omitzero"`
	ContextWindow   int         `json:"context_window"`
	MaxOutputTokens int         `json:"max_output_tokens"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

type ModelSettings struct {
	Price           *toll.Price `json:"price"`
	ContextWindow   int         `json:"context_window"`
	MaxOutputTokens int         `json:"max_output_tokens"`
}

type ModelPatch struct {
	Price           Nullable[toll.Price] `json:"price,omitzero"`
	ContextWindow   *int                 `json:"context_window,omitzero"`
	MaxOutputTokens *int                 `json:"max_output_tokens,omitzero"`
}

type ModelInfo struct {
	Name      string   `json:"name"`
	Context   int      `json:"context"`
	Output    int      `json:"output"`
	Input     []string `json:"input_modalities,omitzero"`
	Outputs   []string `json:"output_modalities,omitzero"`
	Reasoning bool     `json:"reasoning"`
	ToolCall  bool     `json:"tool_call"`
	Providers []string `json:"providers,omitzero"`
}

type ModelView struct {
	Name            string      `json:"name"`
	Info            *ModelInfo  `json:"info,omitzero"`
	Override        *Model      `json:"override,omitzero"`
	Price           *toll.Price `json:"price,omitzero"`
	ContextWindow   int         `json:"context_window"`
	MaxOutputTokens int         `json:"max_output_tokens"`
}

type CatalogSource struct {
	Name      string    `json:"source"`
	URL       string    `json:"url"`
	Models    int       `json:"models"`
	SyncedAt  time.Time `json:"synced_at"`
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error"`
}

type SyncReport struct {
	Source   string   `json:"source"`
	Skipped  bool     `json:"skipped"`
	Error    string   `json:"error"`
	Models   int      `json:"models"`
	Added    []string `json:"added,omitzero"`
	Removed  []string `json:"removed,omitzero"`
	Repriced []string `json:"repriced,omitzero"`
	First    bool     `json:"first"`
}

type UnpricedTarget struct {
	Route    string `json:"route"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Fallback bool   `json:"fallback"`
	Partial  bool   `json:"partial"`
	Refused  string `json:"refused"`
}

type TargetStatus struct {
	Provider          string     `json:"provider"`
	Model             string     `json:"model"`
	Credential        string     `json:"credential"`
	Via               []string   `json:"via"`
	Priority          int        `json:"priority"`
	Weight            int        `json:"weight"`
	Available         bool       `json:"available"`
	UnavailableReason string     `json:"unavailable_reason"`
	CoolingUntil      *time.Time `json:"cooling_until"`
	RateLimited       bool       `json:"rate_limited"`
	TTFTMillis        *int64     `json:"ttft_ms"`
	TokensPerSecond   float64    `json:"tokens_per_second"`
	Samples           int        `json:"samples"`
	MeasuredAt        *time.Time `json:"measured_at"`
}

type AppliedPresets struct {
	Created []Route      `json:"created"`
	Skipped []PresetSkip `json:"skipped,omitzero"`
}

type PresetSkip struct {
	Model  string `json:"model"`
	Route  string `json:"route"`
	Reason string `json:"reason"`
}

type ApplyPresetsRequest struct {
	Provider string   `json:"provider"`
	Models   []string `json:"models,omitzero"`
}

type PresetModel struct {
	Preset      string      `json:"preset"`
	Model       string      `json:"model"`
	Route       string      `json:"route"`
	Kind        string      `json:"kind"`
	Info        ModelInfo   `json:"info"`
	Price       *toll.Price `json:"price,omitzero"`
	Currency    string      `json:"currency"`
	Listed      *toll.Price `json:"listed_price,omitzero"`
	Source      string      `json:"source"`
	Checked     string      `json:"checked"`
	Charged     *toll.Price `json:"charged,omitempty"`
	PriceSource string      `json:"price_source,omitempty"`
	Routes      []string    `json:"routes,omitempty"`
}

type RouteStatus struct {
	Route           string         `json:"route"`
	Strategy        string         `json:"strategy"`
	Status          []TargetStatus `json:"status"`
	Queued          int            `json:"queued"`
	QueueLimit      int            `json:"queue_limit"`
	QueueWaitMillis int            `json:"queue_wait_ms"`
}

type CatalogStatus struct {
	Sources []CatalogSource `json:"sources"`
	Models  int             `json:"models"`
}
