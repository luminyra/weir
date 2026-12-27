// Package usage defines the immutable record of a model request.
package usage

import (
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/safety"
)

// CostStatus says how far the cost of a request can be trusted.
type CostStatus string

// The statuses of a cost.
const (
	// CostExact is the price of the usage the provider reported, or of
	// what it bills by, such as characters. A request that was refused or
	// that a provider answered with an error cost exactly nothing.
	CostExact CostStatus = "exact"
	// CostEstimated is the price of what weir counted itself, since the
	// answer broke off or the provider reported no usage, or a price of
	// the fallback. It does not change any more.
	CostEstimated CostStatus = "estimated"
	// CostPending is a request that has not ended.
	CostPending CostStatus = "pending"
	// CostUnknown is a request that a provider may bill for though weir
	// cannot tell how much: it got no usable answer, weir stopped during
	// the request, or the model has no full price.
	CostUnknown CostStatus = "unknown"
)

// Worse returns the less certain of two statuses; an empty one says
// nothing.
func (s CostStatus) Worse(o CostStatus) CostStatus {
	order := []CostStatus{"", CostExact, CostEstimated, CostUnknown, CostPending}
	return order[max(slices.Index(order, s), slices.Index(order, o))]
}

// Settled reports a cost that can be charged to a customer.
func (s CostStatus) Settled() bool { return s == CostExact || s == CostEstimated }

// Record is one request's record.
type Record struct {
	ApplicationID *uuid.UUID `json:"application_id,omitempty"`
	ID            uuid.UUID  `json:"id"`
	CreatedAt     time.Time  `json:"created_at"`
	RequestID     string     `json:"request_id,omitempty"`
	MemberID      *uuid.UUID `json:"member_id,omitempty"`
	KeyID         string     `json:"key_id,omitempty"`
	ProjectID     *uuid.UUID `json:"project_id,omitempty"`
	Route         string     `json:"route,omitempty"`
	Provider      string     `json:"provider,omitempty"`
	Credential    string     `json:"credential,omitempty"`
	// Session is the client's session, from X-Session-Id, Session_id or
	// X-Claude-Code-Session-Id.
	Session string `json:"session,omitempty"`
	// EndUser is the application's own ID of its user the request was
	// for, which only keys with end users may name.
	EndUser string `json:"end_user,omitempty"`
	// Resource is the application's opaque resource ID for this end user.
	Resource string `json:"resource,omitempty"`
	// TraceID is the request's W3C trace ID, which its spans and log
	// records carry as trace_id.
	TraceID         string         `json:"trace_id,omitempty"`
	UpstreamModel   string         `json:"upstream_model,omitempty"`
	ClientDialect   string         `json:"client_dialect,omitempty"`
	UpstreamDialect string         `json:"upstream_dialect,omitempty"`
	Stream          bool           `json:"stream,omitempty"`
	Status          int            `json:"status"`
	ErrorKind       string         `json:"error_kind,omitempty"`
	Attempts        int            `json:"attempts"`
	RoutingEvents   []RoutingEvent `json:"routing_events,omitempty"`
	// Safety is what content policies found, without the text.
	Safety          []safety.Finding `json:"safety,omitempty"`
	InputTokens     int64            `json:"input_tokens"`
	CacheReadTokens int64            `json:"cache_read_tokens"`
	CacheWrite5m    int64            `json:"cache_write_5m_tokens"`
	CacheWrite1h    int64            `json:"cache_write_1h_tokens"`
	OutputTokens    int64            `json:"output_tokens"`
	ReasoningTokens int64            `json:"reasoning_tokens"`
	// AudioInputTokens and AudioOutputTokens are the audio tokens of a
	// speech request whose provider counts them, apart from the text
	// tokens in InputTokens and OutputTokens.
	AudioInputTokens  int64 `json:"audio_input_tokens,omitempty"`
	AudioOutputTokens int64 `json:"audio_output_tokens,omitempty"`
	// AudioSeconds is how long the audio of a speech request plays: the
	// audio transcribed or translated, or the audio generated.
	AudioSeconds int64 `json:"audio_seconds,omitempty"`
	// Characters are the characters of the text a speech request
	// speaks.
	Characters int64 `json:"characters,omitempty"`
	// ImageInputTokens and ImageOutputTokens are the image tokens of an
	// image request whose provider counts them, apart from the text
	// tokens; InputImages and OutputImages the images it sent and got.
	ImageInputTokens  int64 `json:"image_input_tokens,omitempty"`
	ImageOutputTokens int64 `json:"image_output_tokens,omitempty"`
	InputImages       int64 `json:"input_images,omitempty"`
	OutputImages      int64 `json:"output_images,omitempty"`
	// WebSearchCalls counts the web searches the provider ran for the
	// request, priced at the model's web_search_calls rate.
	WebSearchCalls int64       `json:"web_search_calls,omitempty"`
	Cost           toll.Amount `json:"cost"`
	CostStatus     CostStatus  `json:"cost_status"`
	// CostMayBeLow says that an estimated cost has a part nobody saw, such
	// as reasoning. It is left out, or guessed for an application that
	// charges for its usage, and then as easily too high as too low.
	CostMayBeLow   bool   `json:"cost_may_be_low,omitempty"`
	Unpriced       bool   `json:"unpriced,omitempty"`
	TTFTMillis     int    `json:"ttft_ms,omitempty"`
	DurationMillis int    `json:"duration_ms"`
	ClientIP       string `json:"client_ip,omitempty"`
	UserAgent      string `json:"user_agent,omitempty"`
}

// RoutingEvent identifies a candidate the router skipped or marked for retry.
type RoutingEvent struct {
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	Provider   string `json:"provider"`
	Credential string `json:"credential,omitempty"`
	Model      string `json:"model"`
	Status     int    `json:"status,omitempty"`
	WaitMillis int    `json:"wait_ms,omitempty"`
}

// Tokens are a request's token counts: the input buckets do not overlap,
// and Output includes Reasoning. WebSearches counts the searches of a
// provider's built-in web search, which it bills per call.
type Tokens struct {
	Input, CacheRead, CacheWrite5m, CacheWrite1h, Output, Reasoning, WebSearches int64
}

// IsZero reports whether no token was counted.
func (t Tokens) IsZero() bool { return t == Tokens{} }
