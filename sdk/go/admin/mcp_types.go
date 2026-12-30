package admin

import (
	"encoding/json/jsontext"
	"time"
)

type MCPServer struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	URL          string    `json:"url"`
	Enabled      bool      `json:"enabled"`
	HasToken     bool      `json:"has_token"`
	HeaderNames  []string  `json:"header_names,omitzero"`
	Timeout      int       `json:"timeout_ms"`
	MaxResult    int64     `json:"max_result_bytes"`
	RPM          int       `json:"rpm"`
	LogArguments bool      `json:"log_arguments"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type MCPTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Input       map[string]any `json:"input_schema"`
	Annotations MCPAnnotations `json:"annotations"`
}

type CreateMCPServerRequest struct {
	Name          string            `json:"name,omitzero"`
	Description   string            `json:"description,omitzero"`
	URL           string            `json:"url,omitzero"`
	Enabled       bool              `json:"enabled,omitzero"`
	Token         string            `json:"token,omitzero"`
	Headers       map[string]string `json:"headers,omitzero"`
	TimeoutMillis int               `json:"timeout_ms,omitzero"`
	MaxResult     int64             `json:"max_result_bytes,omitzero"`
	RPM           int               `json:"rpm,omitzero"`
	LogArguments  bool              `json:"log_arguments,omitzero"`
}

type MCPServerPatch struct {
	Name          *string           `json:"name,omitzero"`
	Description   *string           `json:"description,omitzero"`
	URL           *string           `json:"url,omitzero"`
	Enabled       *bool             `json:"enabled,omitzero"`
	Token         *string           `json:"token,omitzero"`
	Headers       map[string]string `json:"headers,omitzero"`
	TimeoutMillis *int              `json:"timeout_ms,omitzero"`
	MaxResult     *int64            `json:"max_result_bytes,omitzero"`
	RPM           *int              `json:"rpm,omitzero"`
	LogArguments  *bool             `json:"log_arguments,omitzero"`
}

type MCPAnnotations struct {
	Title       string `json:"title"`
	ReadOnly    *bool  `json:"readOnlyHint,omitzero"`
	Destructive *bool  `json:"destructiveHint,omitzero"`
	Idempotent  *bool  `json:"idempotentHint,omitzero"`
	OpenWorld   *bool  `json:"openWorldHint,omitzero"`
}

type MCPSkipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type MCPGrant struct {
	Server      string    `json:"server_id"`
	Application string    `json:"application_id"`
	Tools       []string  `json:"tools"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type MCPCall struct {
	ID             string         `json:"id"`
	CreatedAt      time.Time      `json:"created_at"`
	ApplicationID  *string        `json:"application_id,omitzero"`
	MemberID       *string        `json:"member_id,omitzero"`
	KeyID          string         `json:"key_id"`
	Server         string         `json:"server"`
	Tool           string         `json:"tool"`
	Outcome        string         `json:"outcome"`
	RequestBytes   int64          `json:"request_bytes"`
	ResultBytes    int64          `json:"result_bytes"`
	DurationMillis int            `json:"duration_ms"`
	TraceID        string         `json:"trace_id"`
	ClientIP       string         `json:"client_ip"`
	UserAgent      string         `json:"user_agent"`
	Arguments      jsontext.Value `json:"arguments"`
	Safety         []Finding      `json:"safety,omitzero"`
}

type MCPTools struct {
	Tools           []MCPTool    `json:"tools"`
	Skipped         []MCPSkipped `json:"skipped"`
	ProtocolVersion string       `json:"protocol_version"`
	ReadAt          time.Time    `json:"read_at"`
	Error           string       `json:"error"`
}

type MCPCallQuery struct {
	PageQuery
	Application, Member, Server, Outcome string
}

type MCPGrantRequest struct {
	Tools []string `json:"tools"`
}
