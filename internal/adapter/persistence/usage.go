package persistence

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/toll"
)

// Usage is one request's record.
type Usage struct {
	ID         uuid.UUID  `json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	RequestID  string     `json:"request_id,omitempty"`
	MemberID   *uuid.UUID `json:"member_id,omitempty"`
	KeyID      string     `json:"key_id,omitempty"`
	ProjectID  *uuid.UUID `json:"project_id,omitempty"`
	Route      string     `json:"route,omitempty"`
	Provider   string     `json:"provider,omitempty"`
	Credential string     `json:"credential,omitempty"`
	// Session is the client's session, from X-Session-Id, Session_id or
	// X-Claude-Code-Session-Id.
	Session string `json:"session,omitempty"`
	// TraceID is the request's W3C trace ID, which its spans and log
	// records carry as trace_id.
	TraceID         string      `json:"trace_id,omitempty"`
	UpstreamModel   string      `json:"upstream_model,omitempty"`
	ClientDialect   string      `json:"client_dialect,omitempty"`
	UpstreamDialect string      `json:"upstream_dialect,omitempty"`
	Stream          bool        `json:"stream,omitempty"`
	Status          int         `json:"status"`
	ErrorKind       string      `json:"error_kind,omitempty"`
	Attempts        int         `json:"attempts"`
	InputTokens     int64       `json:"input_tokens"`
	CacheReadTokens int64       `json:"cache_read_tokens"`
	CacheWrite5m    int64       `json:"cache_write_5m_tokens"`
	CacheWrite1h    int64       `json:"cache_write_1h_tokens"`
	OutputTokens    int64       `json:"output_tokens"`
	ReasoningTokens int64       `json:"reasoning_tokens"`
	Cost            toll.Amount `json:"cost"`
	Unpriced        bool        `json:"unpriced,omitempty"`
	TTFTMillis      int         `json:"ttft_ms,omitempty"`
	DurationMillis  int         `json:"duration_ms"`
	ClientIP        string      `json:"client_ip,omitempty"`
	UserAgent       string      `json:"user_agent,omitempty"`
}

type usagePO struct {
	ID              uuid.UUID   `db:"id,pk"`
	CreatedAt       time.Time   `db:"created_at,pk"`
	RequestID       string      `db:"request_id"`
	MemberID        *uuid.UUID  `db:"member_id"`
	KeyID           string      `db:"key_id"`
	ProjectID       *uuid.UUID  `db:"project_id"`
	Route           string      `db:"route"`
	Provider        string      `db:"provider"`
	Credential      string      `db:"credential"`
	Session         string      `db:"session"`
	TraceID         string      `db:"trace_id"`
	UpstreamModel   string      `db:"upstream_model"`
	ClientDialect   string      `db:"client_dialect"`
	UpstreamDialect string      `db:"upstream_dialect"`
	Stream          bool        `db:"stream"`
	Status          int         `db:"status"`
	ErrorKind       string      `db:"error_kind"`
	Attempts        int         `db:"attempts"`
	InputTokens     int64       `db:"input_tokens"`
	CacheReadTokens int64       `db:"cache_read_tokens"`
	CacheWrite5m    int64       `db:"cache_write_5m_tokens"`
	CacheWrite1h    int64       `db:"cache_write_1h_tokens"`
	OutputTokens    int64       `db:"output_tokens"`
	ReasoningTokens int64       `db:"reasoning_tokens"`
	Cost            toll.Amount `db:"cost"`
	Unpriced        bool        `db:"unpriced"`
	TTFTMillis      int         `db:"ttft_ms"`
	DurationMillis  int         `db:"duration_ms"`
	ClientIP        string      `db:"client_ip"`
	UserAgent       string      `db:"user_agent"`
}

// InsertUsage writes records in one statement.
func (s *Store) InsertUsage(ctx context.Context, records []Usage) error {
	if len(records) == 0 {
		return nil
	}
	rows := make([]usagePO, len(records))
	for i, u := range records {
		rows[i] = usagePO(u)
		rows[i].CreatedAt = u.CreatedAt.UTC()
	}
	return s.usage.InsertAll(ctx, rows)
}

// EnsurePartitions creates the monthly usage partitions up to ahead months
// from now and reports how many it created.
func (s *Store) EnsurePartitions(ctx context.Context, ahead int) (int, error) {
	type result struct {
		N int `db:"n"`
	}
	r, err := s.db.Get[result](ctx, "SELECT weir_ensure_usage_partitions(@ahead) AS n", cask.Args{"ahead": ahead})
	return r.N, err
}

// partitionName is the name of a monthly usage partition.
var partitionName = regexp.MustCompile(`^usage_logs_([0-9]{4})([0-9]{2})$`)

// DropUsageBefore drops the monthly usage partitions that end at or before
// cutoff, deletes the older rows of the default partition, and returns the
// partitions dropped.
func (s *Store) DropUsageBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	type part struct {
		Name string `db:"name"`
	}
	parts, err := s.db.List[part](ctx, `SELECT c.relname AS name FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
WHERE i.inhparent = 'usage_logs'::regclass ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	var dropped []string
	for _, p := range parts {
		m := partitionName.FindStringSubmatch(p.Name)
		if m == nil {
			continue
		}
		year, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		end := time.Date(year, time.Month(month)+1, 1, 0, 0, 0, 0, time.UTC)
		if end.After(cutoff) {
			continue
		}
		if _, err := s.db.Exec(ctx, `DROP TABLE IF EXISTS "`+p.Name+`"`); err != nil {
			return dropped, err
		}
		dropped = append(dropped, p.Name)
	}
	_, err = s.db.Exec(ctx, "DELETE FROM usage_logs_default WHERE created_at < @cutoff", cask.Args{"cutoff": cutoff.UTC()})
	return dropped, err
}

// GroupBy is a dimension of a usage summary.
type GroupBy string

// The dimensions.
const (
	ByMember   GroupBy = "member"
	ByProject  GroupBy = "project"
	ByKey      GroupBy = "key"
	ByRoute    GroupBy = "route"
	ByProvider GroupBy = "provider"
	// ByCredential groups by provider and credential label, as
	// "provider/label".
	ByCredential GroupBy = "credential"
	ByModel      GroupBy = "model"
	ByDay        GroupBy = "day"
	// BySession groups by the client's session; requests without one
	// form the group "".
	BySession GroupBy = "session"
)

var groupColumns = map[GroupBy]string{
	ByMember:     "COALESCE(member_id::text, '')",
	ByProject:    "COALESCE(project_id::text, '')",
	ByKey:        "key_id",
	ByRoute:      "route",
	ByProvider:   "provider",
	ByCredential: "provider || '/' || credential",
	ByModel:      "upstream_model",
	ByDay:        "to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')",
	BySession:    "session",
}

// UsageQuery selects requests for a summary.
type UsageQuery struct {
	From, To time.Time
	By       GroupBy
	// Member and Project, when set, keep only their requests.
	Member  *uuid.UUID
	Project *uuid.UUID
	// Session, when set, keeps only the requests of a client session.
	Session string
}

// UsageRow is one group of a summary.
type UsageRow struct {
	Group           string      `json:"group" db:"grp"`
	Name            string      `json:"name,omitempty" db:"-"`
	Requests        int64       `json:"requests" db:"requests"`
	Errors          int64       `json:"errors" db:"errors"`
	InputTokens     int64       `json:"input_tokens" db:"input_tokens"`
	CacheReadTokens int64       `json:"cache_read_tokens" db:"cache_read_tokens"`
	CacheWrite      int64       `json:"cache_write_tokens" db:"cache_write_tokens"`
	OutputTokens    int64       `json:"output_tokens" db:"output_tokens"`
	Cost            toll.Amount `json:"cost" db:"cost"`
}

// ErrBadGroup reports an unknown summary dimension.
var ErrBadGroup = errors.New("unknown group_by")

// SummarizeUsage totals requests by a dimension, most expensive first.
func (s *Store) SummarizeUsage(ctx context.Context, q UsageQuery) ([]UsageRow, error) {
	col, ok := groupColumns[q.By]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrBadGroup, q.By)
	}
	query := "SELECT " + col + ` AS grp, count(*) AS requests,
		count(*) FILTER (WHERE status >= 400) AS errors,
		COALESCE(sum(input_tokens), 0) AS input_tokens,
		COALESCE(sum(cache_read_tokens), 0) AS cache_read_tokens,
		COALESCE(sum(cache_write_5m_tokens + cache_write_1h_tokens), 0) AS cache_write_tokens,
		COALESCE(sum(output_tokens), 0) AS output_tokens,
		COALESCE(sum(cost), 0) AS cost
		FROM usage_logs WHERE created_at >= @from AND created_at < @to`
	args := cask.Args{"from": q.From, "to": q.To}
	if q.Member != nil {
		query += " AND member_id = @member"
		args["member"] = *q.Member
	}
	if q.Project != nil {
		query += " AND project_id = @project"
		args["project"] = *q.Project
	}
	if q.Session != "" {
		query += " AND session = @session"
		args["session"] = q.Session
	}
	query += " GROUP BY 1 ORDER BY cost DESC, requests DESC, 1"
	return s.db.List[UsageRow](ctx, query, args)
}

// isForeignKey reports a PostgreSQL foreign key violation.
func isForeignKey(err error) bool {
	var state interface{ SQLState() string }
	return errors.As(err, &state) && state.SQLState() == "23503"
}
