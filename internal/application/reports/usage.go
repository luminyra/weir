package reports

import (
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/toll"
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
	// Member keeps one member's records.
	Member *uuid.UUID
	// Session keeps one client session's records.
	Session string
	// TraceID keeps the record of one trace.
	TraceID string
}
