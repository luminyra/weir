package routes

import (
	"time"
)

// TargetStatus is what one instance knows of a route's target with one of
// its provider's credentials: whether it takes requests now, and how fast
// it answered lately.
type TargetStatus struct {
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Credential string `json:"credential,omitzero"`
	// Via names the nested routes, outermost first, that lead to the
	// target.
	Via      []string `json:"via,omitzero"`
	Priority int      `json:"priority,omitzero"`
	Weight   int      `json:"weight,omitzero"`
	// Available is true when the target and credential may take a
	// request now.
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailable_reason,omitempty"`
	// CoolingUntil is when a cooldown ends; RateLimited says it is one
	// for a rate limit.
	CoolingUntil *time.Time `json:"cooling_until,omitzero"`
	RateLimited  bool       `json:"rate_limited,omitzero"`
	// TTFTMillis and TokensPerSecond are this instance's moving averages
	// of the time to the first token and the output speed, over Samples
	// requests, the last at MeasuredAt; absent before the first.
	TTFTMillis      *int64     `json:"ttft_ms,omitzero"`
	TokensPerSecond float64    `json:"tokens_per_second,omitzero"`
	Samples         int        `json:"samples,omitzero"`
	MeasuredAt      *time.Time `json:"measured_at,omitzero"`
}

// UnpricedTarget is a route target whose model has no full price of its own.
type UnpricedTarget struct {
	Route    string `json:"route"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Fallback is true when pricing.fallback prices it.
	Fallback bool `json:"fallback"`
	// Partial is true when the price lacks a rate requests are billed by.
	Partial bool `json:"partial"`
	// Refused is what an application that charges for its usage is refused
	// with the target: "all", "web_search", "plain_text", "plain_audio" or
	// "image_edit"; empty for nothing.
	Refused string `json:"refused"`
}
