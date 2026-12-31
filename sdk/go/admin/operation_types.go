package admin

import (
	"time"

	"github.com/luminyra/toll"
)

type Status struct {
	Routes   int      `json:"routes"`
	Problems []string `json:"problems"`
	Budgets  bool     `json:"budgets"`
	MCP      bool     `json:"mcp"`
}

type CredentialCapacity struct {
	ProviderID     string  `json:"provider_id"`
	Provider       string  `json:"provider"`
	CredentialID   *string `json:"credential_id,omitzero"`
	Credential     string  `json:"credential"`
	MaxConcurrency int     `json:"max_concurrency"`
	InFlight       *int    `json:"in_flight,omitzero"`
	Disabled       bool    `json:"disabled"`
}

type AuditEntry struct {
	ID            string         `json:"id"`
	CreatedAt     time.Time      `json:"created_at"`
	ActorKeyID    string         `json:"actor_key_id"`
	ActorMemberID *string        `json:"actor_member_id,omitzero"`
	Action        string         `json:"action"`
	Resource      string         `json:"resource"`
	ResourceID    string         `json:"resource_id"`
	Detail        map[string]any `json:"detail,omitzero"`
}

type UsageRecord struct {
	ApplicationID     *string        `json:"application_id,omitzero"`
	ID                string         `json:"id"`
	CreatedAt         time.Time      `json:"created_at"`
	RequestID         string         `json:"request_id"`
	MemberID          *string        `json:"member_id,omitzero"`
	KeyID             string         `json:"key_id"`
	ProjectID         *string        `json:"project_id,omitzero"`
	Route             string         `json:"route"`
	Provider          string         `json:"provider"`
	Credential        string         `json:"credential"`
	Session           string         `json:"session"`
	EndUser           string         `json:"end_user"`
	Resource          string         `json:"resource"`
	TraceID           string         `json:"trace_id"`
	UpstreamModel     string         `json:"upstream_model"`
	ClientDialect     string         `json:"client_dialect"`
	UpstreamDialect   string         `json:"upstream_dialect"`
	Stream            bool           `json:"stream"`
	Status            int            `json:"status"`
	ErrorKind         string         `json:"error_kind"`
	Attempts          int            `json:"attempts"`
	RoutingEvents     []RoutingEvent `json:"routing_events,omitzero"`
	Safety            []Finding      `json:"safety,omitzero"`
	InputTokens       int64          `json:"input_tokens"`
	CacheReadTokens   int64          `json:"cache_read_tokens"`
	CacheWrite5m      int64          `json:"cache_write_5m_tokens"`
	CacheWrite1h      int64          `json:"cache_write_1h_tokens"`
	OutputTokens      int64          `json:"output_tokens"`
	ReasoningTokens   int64          `json:"reasoning_tokens"`
	AudioInputTokens  int64          `json:"audio_input_tokens"`
	AudioOutputTokens int64          `json:"audio_output_tokens"`
	AudioSeconds      int64          `json:"audio_seconds"`
	Characters        int64          `json:"characters"`
	ImageInputTokens  int64          `json:"image_input_tokens"`
	ImageOutputTokens int64          `json:"image_output_tokens"`
	InputImages       int64          `json:"input_images"`
	OutputImages      int64          `json:"output_images"`
	WebSearchCalls    int64          `json:"web_search_calls"`
	Cost              toll.Amount    `json:"cost"`
	CostStatus        string         `json:"cost_status"`
	CostMayBeLow      bool           `json:"cost_may_be_low"`
	Unpriced          bool           `json:"unpriced"`
	TTFTMillis        int            `json:"ttft_ms"`
	DurationMillis    int            `json:"duration_ms"`
	ClientIP          string         `json:"client_ip"`
	UserAgent         string         `json:"user_agent"`
}

type RoutingEvent struct {
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	Provider   string `json:"provider"`
	Credential string `json:"credential"`
	Model      string `json:"model"`
	Status     int    `json:"status"`
	WaitMillis int    `json:"wait_ms"`
}

type GatewayStatus struct {
	Mode     string    `json:"mode"`
	Revision int64     `json:"revision"`
	Draft    string    `json:"draft"`
	Changes  Changes   `json:"changes"`
	Releases []Release `json:"releases"`
	Nodes    []Node    `json:"nodes"`
}

type Changes struct {
	Routes    []string `json:"routes"`
	Providers []string `json:"providers"`
}

type Node struct {
	ID           string    `json:"id"`
	Version      string    `json:"version"`
	Revision     int64     `json:"revision"`
	Online       bool      `json:"online"`
	Draining     bool      `json:"draining"`
	AppliedDrain bool      `json:"applied_drain"`
	Inflight     int64     `json:"inflight"`
	Requests     int64     `json:"requests"`
	SeenAt       time.Time `json:"seen_at"`
	Error        bool      `json:"error"`
	// Reason says why Error is set.
	Reason string `json:"reason"`
	// ReleaseSchema is the newest release schema the node reads.
	ReleaseSchema int `json:"release_schema"`
}

type Release struct {
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"created_at"`
	Source    int64     `json:"source"`
	Routes    int       `json:"routes"`
	Providers int       `json:"providers"`
}

type UsageQuery struct {
	PageQuery
	From, To                                                  time.Time
	By, Split, Member, Application, Project, Session, EndUser string
}

type RecentUsageQuery struct {
	PageQuery
	From, To                                                time.Time
	Member, Application, Project, Session, EndUser, TraceID string
}

type AuditQuery struct {
	PageQuery
	From, To                time.Time
	Actor, Action, Resource string
}

type Capacity struct {
	Credentials []CredentialCapacity `json:"credentials"`
	AsOf        time.Time            `json:"as_of"`
}

type RecentRouting struct {
	Requests []UsageRecord `json:"requests"`
	Since    time.Time     `json:"since"`
}

type PublishRequest struct {
	Revision int64  `json:"revision"`
	Draft    string `json:"draft"`
}

type RollbackRequest struct {
	Revision int64 `json:"revision"`
	Source   int64 `json:"source"`
}

type DrainRequest struct {
	ID       string `json:"id"`
	Draining bool   `json:"draining"`
}
