package reports

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
)

// GroupBy is a dimension of a usage summary.
type GroupBy string

// The dimensions.
const (
	ByApplication GroupBy = "application"
	ByMember      GroupBy = "member"
	ByProject     GroupBy = "project"
	ByKey         GroupBy = "key"
	ByRoute       GroupBy = "route"
	ByProvider    GroupBy = "provider"
	// ByCredential groups by provider and credential label, as
	// "provider/label".
	ByCredential GroupBy = "credential"
	ByModel      GroupBy = "model"
	ByDay        GroupBy = "day"
	// BySession groups by the client's session; requests without one
	// form the group "".
	BySession GroupBy = "session"
	// ByEndUser groups the requests that name an end user by them, within
	// one application, in pages ordered by end user.
	ByEndUser GroupBy = "end_user"
)

// ErrBadGroup reports an unknown summary dimension.
var ErrBadGroup = errors.New("unknown group_by")

// UsageQuery selects requests for a summary.
type UsageQuery struct {
	Application *uuid.UUID
	From, To    time.Time
	By          GroupBy
	// Split, when set, divides each group by a second dimension, such as
	// each day by model.
	Split GroupBy
	// Member and Project, when set, keep only their requests.
	Member  *uuid.UUID
	Project *uuid.UUID
	// Session, when set, keeps only the requests of a client session.
	Session string
	// EndUsers keeps only the requests that name an end user, and EndUser
	// those of one. IDs are an application's own, so both go with
	// Application.
	EndUsers bool
	EndUser  string
	Resource string
	// Limit and After page a summary by end user: at most Limit rows
	// after After.
	Limit int
	After EndUserRow
}

// EndUserRow is a place in a summary by end user: a group's end user and
// its split. Its zero value is the start.
type EndUserRow struct{ EndUser, Split string }

// cursor is the row as a page's cursor. An end user's ID has no space, so
// the first one ends it.
func (r EndUserRow) cursor() string {
	return base64.RawURLEncoding.EncodeToString([]byte(r.EndUser + " " + r.Split))
}

// parseEndUserCursor reads a cursor; an empty one is the start.
func parseEndUserCursor(s string) (EndUserRow, error) {
	if s == "" {
		return EndUserRow{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	endUser, split, ok := strings.Cut(string(b), " ")
	if err != nil || !ok || domain.ValidateEndUser("after", endUser) != nil || !utf8.ValidString(split) || strings.Contains(split, "\x00") {
		return EndUserRow{}, domain.Invalid("after", "is not a cursor of this list")
	}
	return EndUserRow{EndUser: endUser, Split: split}, nil
}

// UsageRow is one group of a summary.
type UsageRow struct {
	Group string `json:"group" db:"grp"`
	Name  string `json:"name,omitempty" db:"-"`
	// Split and SplitName are the second dimension's value and name when
	// the summary is split.
	Split           string `json:"split,omitempty" db:"split"`
	SplitName       string `json:"split_name,omitempty" db:"-"`
	Requests        int64  `json:"requests" db:"requests"`
	Errors          int64  `json:"errors" db:"errors"`
	InputTokens     int64  `json:"input_tokens" db:"input_tokens"`
	CacheReadTokens int64  `json:"cache_read_tokens" db:"cache_read_tokens"`
	CacheWrite      int64  `json:"cache_write_tokens" db:"cache_write_tokens"`
	OutputTokens    int64  `json:"output_tokens" db:"output_tokens"`
	// AudioTokens are the audio tokens of speech requests, input and
	// output.
	AudioTokens int64 `json:"audio_tokens" db:"audio_tokens"`
	// AudioSeconds is the audio transcribed, translated or generated.
	AudioSeconds int64 `json:"audio_seconds" db:"audio_seconds"`
	// Characters are the characters of text spoken.
	Characters int64 `json:"characters" db:"characters"`
	// ImageTokens are the image tokens of image requests, input and
	// output; OutputImages the images generated.
	ImageTokens  int64 `json:"image_tokens" db:"image_tokens"`
	OutputImages int64 `json:"output_images" db:"output_images"`
	// WebSearchCalls are the web searches providers ran.
	WebSearchCalls int64       `json:"web_search_calls" db:"web_search_calls"`
	Cost           toll.Amount `json:"cost" db:"cost"`
	// EstimatedCost is the part of Cost that weir estimated, and
	// UnknownRequests the requests whose cost it does not know.
	EstimatedCost   toll.Amount `json:"estimated_cost" db:"estimated_cost"`
	UnknownRequests int64       `json:"unknown_requests" db:"unknown_requests"`
	// The median time to the first token of the requests that streamed
	// one, and the median and 95th percentile durations of the successful
	// requests, in milliseconds; 0 without such requests.
	TTFTP50     int64 `json:"ttft_p50_ms" db:"ttft_p50_ms"`
	DurationP50 int64 `json:"duration_p50_ms" db:"duration_p50_ms"`
	DurationP95 int64 `json:"duration_p95_ms" db:"duration_p95_ms"`
}

// UsageFilter selects usage records; its zero value selects all.
type UsageFilter struct {
	Application *uuid.UUID
	// Member keeps one member's records, and Project one project's.
	Member  *uuid.UUID
	Project *uuid.UUID
	// Session keeps one client session's records.
	Session string
	// EndUser keeps the records of one end user of Application.
	EndUser string
	// TraceID keeps the record of one trace.
	TraceID string
	// From is included, To is not; a zero time is no bound.
	From, To time.Time
}
