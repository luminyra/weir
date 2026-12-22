// Package mcp holds the Model Context Protocol servers whose tools weir
// offers to applications, which application may use which tool, and the
// log of the calls.
package mcp

import (
	"encoding/json/jsontext"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/safety"
)

// Separator stands between a server's name and its tool's name in the
// names weir gives to clients. Server names hold no underscore, so the
// first one ends the server's name.
const Separator = "__"

// The limits of a server's settings.
const (
	maxHeaders     = 32
	maxHeaderValue = 8 << 10
	maxToken       = 16 << 10
	MaxTools       = 1000 // the names in one allow list
	MaxTimeout     = 10 * time.Minute
	MaxResultBytes = 64 << 20
)

// Server is an upstream MCP server.
type Server struct {
	ID uuid.UUID `json:"id"`
	// Name is the prefix of its tools: lower-case letters, digits and
	// hyphens.
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// URL is its Streamable HTTP endpoint.
	URL string `json:"url"`
	// Enabled turns the server on; one that is off is never called.
	Enabled bool `json:"enabled"`
	// Token is sent as a bearer token, and Headers besides it. Both are
	// secrets and never shown after they are set.
	Token   string            `json:"token,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// TimeoutMillis bounds one call; zero is the configuration's default.
	TimeoutMillis int `json:"timeout_ms,omitempty"`
	// MaxResult bounds the bytes of one answer; zero is the default.
	MaxResult int64 `json:"max_result_bytes,omitempty"`
	// RPM caps the calls to the server a minute, by all keys together;
	// zero is no cap.
	RPM int `json:"rpm,omitempty"`
	// LogArguments keeps the arguments of its calls in the call log.
	LogArguments bool      `json:"log_arguments"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

var serverName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// reserved are the headers the protocol or HTTP itself sets.
var reserved = map[string]bool{
	"Accept": true, "Accept-Encoding": true, "Connection": true, "Content-Encoding": true, "Content-Length": true, "Content-Type": true,
	"Host": true, "Last-Event-Id": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true, "User-Agent": true,
}

// Validate checks the server's fields.
func (s *Server) Validate() error {
	if !serverName.MatchString(s.Name) {
		return domain.Invalid("name", "must be 1 to 32 lower-case letters, digits or hyphens, and neither begin nor end with a hyphen")
	}
	if len(s.Description) > 1000 {
		return domain.Invalid("description", "at most 1000 bytes")
	}
	u, err := url.Parse(s.URL)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(s.URL) > 2048:
		return domain.Invalid("url", "must be an http or https URL")
	case u.User != nil || u.Fragment != "":
		return domain.Invalid("url", "must have neither credentials nor a fragment; put a credential in token or headers")
	}
	if len(s.Token) > maxToken || !headerValue(s.Token) {
		return domain.Invalid("token", "must be at most 16 KiB of printable ASCII")
	}
	if len(s.Headers) > maxHeaders {
		return domain.Invalid("headers", "at most 32 headers")
	}
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(s.Headers)) {
		canonical := http.CanonicalHeaderKey(name)
		switch {
		case !Token(name):
			return domain.Invalid("headers", "a header name is not valid")
		case reserved[canonical] || strings.HasPrefix(canonical, "Mcp-"):
			return domain.Invalid("headers", canonical+" is set by weir")
		case canonical == "Authorization" && s.Token != "":
			return domain.Invalid("headers", "set either token or an Authorization header")
		case seen[canonical]:
			return domain.Invalid("headers", canonical+" is given twice")
		case len(s.Headers[name]) > maxHeaderValue || !headerValue(s.Headers[name]):
			return domain.Invalid("headers", "the value of "+canonical+" must be at most 8 KiB of printable ASCII")
		}
		seen[canonical] = true
	}
	if s.TimeoutMillis < 0 || s.Timeout(0) > MaxTimeout {
		return domain.Invalid("timeout_ms", "must be between 0 and 600000")
	}
	if s.MaxResult < 0 || s.MaxResult > MaxResultBytes {
		return domain.Invalid("max_result_bytes", "must be between 0 and 67108864")
	}
	if s.RPM < 0 || s.RPM > 1_000_000 {
		return domain.Invalid("rpm", "must be between 0 and 1000000")
	}
	return nil
}

// Timeout is how long one call may take, standard when the server sets
// nothing.
func (s *Server) Timeout(standard time.Duration) time.Duration {
	if s.TimeoutMillis == 0 {
		return standard
	}
	return time.Duration(s.TimeoutMillis) * time.Millisecond
}

// Token reports whether s is a token in the sense of HTTP, as header
// names are.
func Token(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && strings.IndexByte("!#$%&'*+-.^_`|~", c) < 0 {
			return false
		}
	}
	return s != ""
}

func headerValue(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return strings.TrimSpace(s) == s
}

// Grant lets an application use a server's tools.
type Grant struct {
	Server      uuid.UUID `json:"server_id"`
	Application uuid.UUID `json:"application_id"`
	// Tools are the server's own names of the tools granted, or "*" alone
	// for all, those it adds later included.
	Tools     []string  `json:"tools"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the grant's tools.
func (g *Grant) Validate() error {
	if len(g.Tools) == 0 {
		return domain.Invalid("tools", `name at least one tool, or "*" for all; delete the grant to take them all away`)
	}
	if len(g.Tools) > MaxTools {
		return domain.Invalid("tools", "at most 1000 tools")
	}
	seen := map[string]bool{}
	for _, t := range g.Tools {
		switch {
		case t == "*" && len(g.Tools) > 1:
			return domain.Invalid("tools", `"*" stands alone`)
		case t != "*" && !ToolName(t):
			return domain.Invalid("tools", "a tool name has 1 to 128 letters, digits, underscores, hyphens and dots")
		case seen[t]:
			return domain.Invalid("tools", t+" is listed twice")
		}
		seen[t] = true
	}
	return nil
}

// Allows reports whether the grant covers a tool, by the server's name of
// it.
func (g *Grant) Allows(tool string) bool {
	return slices.Contains(g.Tools, tool) || (len(g.Tools) == 1 && g.Tools[0] == "*")
}

// ToolName reports whether name is one the protocol allows.
func ToolName(name string) bool {
	for i := range len(name) {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' && c != '.' {
			return false
		}
	}
	return name != "" && len(name) <= 128
}

// Tool is a tool of a server, as the server describes it.
type Tool struct {
	Name        string
	Title       string
	Description string
	Input       map[string]any
	Output      map[string]any
	Annotations Annotations
	// Params are the arguments that go into request headers too.
	Params []Param
}

// Annotations are a server's hints about a tool; nil is unset.
type Annotations struct {
	Title       string `json:"title,omitempty"`
	ReadOnly    *bool  `json:"readOnlyHint,omitempty"`
	Destructive *bool  `json:"destructiveHint,omitempty"`
	Idempotent  *bool  `json:"idempotentHint,omitempty"`
	OpenWorld   *bool  `json:"openWorldHint,omitempty"`
}

// Param is an argument whose value the server wants in the header
// Mcp-Param-<Header>.
type Param struct {
	Header string
	// Path leads to the argument through nested objects.
	Path []string
}

// Skipped is a tool of a server that weir does not offer.
type Skipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Listing is what a server answered when weir asked for its tools.
type Listing struct {
	Tools   []Tool
	Skipped []Skipped
	// Version is the protocol revision weir speaks with the server.
	Version string
}

// Result is the outcome of a tool call that reached the tool.
type Result struct {
	Content    []Content
	Structured jsontext.Value
	IsError    bool
	// Bytes is the size of the server's answer.
	Bytes int64
}

// Content is one block of a result: text, image or audio.
type Content struct {
	Type     string
	Text     string
	Data     []byte
	MIMEType string
}

// The outcomes of a call in the log.
const (
	OutcomeOK             = "ok"
	OutcomeToolError      = "tool_error"
	OutcomeUnknownTool    = "unknown_tool"
	OutcomeInvalid        = "invalid"
	OutcomeRateLimited    = "rate_limited"
	OutcomeContentBlocked = "content_blocked"
	OutcomeUpstreamError  = "upstream_error"
	OutcomeTimeout        = "timeout"
	OutcomeCanceled       = "canceled"
	OutcomeError          = "error"
)

// Call is one record of the call log.
type Call struct {
	ID            uuid.UUID  `json:"id"`
	CreatedAt     time.Time  `json:"created_at"`
	ApplicationID *uuid.UUID `json:"application_id,omitempty"`
	MemberID      *uuid.UUID `json:"member_id,omitempty"`
	KeyID         string     `json:"key_id,omitempty"`
	// Server and Tool are names as they were at the time of the call;
	// Server is empty for a tool no server has.
	Server         string `json:"server,omitempty"`
	Tool           string `json:"tool"`
	Outcome        string `json:"outcome"`
	RequestBytes   int64  `json:"request_bytes"`
	ResultBytes    int64  `json:"result_bytes"`
	DurationMillis int    `json:"duration_ms"`
	TraceID        string `json:"trace_id,omitempty"`
	ClientIP       string `json:"client_ip,omitempty"`
	UserAgent      string `json:"user_agent,omitempty"`
	// Arguments are kept only for a server with LogArguments, as the
	// content policies left them, and only up to MaxLoggedArguments.
	Arguments jsontext.Value `json:"arguments,omitempty"`
	// Safety is what content policies found.
	Safety []safety.Finding `json:"safety,omitempty"`
}

// MaxLoggedArguments bounds the arguments the call log keeps; longer ones
// are left out.
const MaxLoggedArguments = 16 << 10
