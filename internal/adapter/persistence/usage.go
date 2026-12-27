package persistence

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/safety"
	"github.com/luminyra/weir/internal/domain/usage"
)

type Usage = usage.Record

type usageColumns struct {
	ApplicationID     *uuid.UUID           `db:"application_id"`
	ID                uuid.UUID            `db:"id,pk"`
	CreatedAt         time.Time            `db:"created_at,pk"`
	RequestID         string               `db:"request_id"`
	MemberID          *uuid.UUID           `db:"member_id"`
	KeyID             string               `db:"key_id"`
	ProjectID         *uuid.UUID           `db:"project_id"`
	Route             string               `db:"route"`
	Provider          string               `db:"provider"`
	Credential        string               `db:"credential"`
	Session           string               `db:"session"`
	EndUser           string               `db:"end_user"`
	Resource          string               `db:"resource"`
	TraceID           string               `db:"trace_id"`
	UpstreamModel     string               `db:"upstream_model"`
	ClientDialect     string               `db:"client_dialect"`
	UpstreamDialect   string               `db:"upstream_dialect"`
	Stream            bool                 `db:"stream"`
	Status            int                  `db:"status"`
	ErrorKind         string               `db:"error_kind"`
	Attempts          int                  `db:"attempts"`
	RoutingEvents     []usage.RoutingEvent `db:"-"`
	Safety            []safety.Finding     `db:"-"`
	InputTokens       int64                `db:"input_tokens"`
	CacheReadTokens   int64                `db:"cache_read_tokens"`
	CacheWrite5m      int64                `db:"cache_write_5m_tokens"`
	CacheWrite1h      int64                `db:"cache_write_1h_tokens"`
	OutputTokens      int64                `db:"output_tokens"`
	ReasoningTokens   int64                `db:"reasoning_tokens"`
	AudioInputTokens  int64                `db:"audio_input_tokens"`
	AudioOutputTokens int64                `db:"audio_output_tokens"`
	AudioSeconds      int64                `db:"audio_seconds"`
	Characters        int64                `db:"characters"`
	ImageInputTokens  int64                `db:"image_input_tokens"`
	ImageOutputTokens int64                `db:"image_output_tokens"`
	InputImages       int64                `db:"input_images"`
	OutputImages      int64                `db:"output_images"`
	WebSearchCalls    int64                `db:"web_search_calls"`
	Cost              toll.Amount          `db:"cost"`
	CostStatus        usage.CostStatus     `db:"cost_status"`
	CostMayBeLow      bool                 `db:"cost_may_be_low"`
	Unpriced          bool                 `db:"unpriced"`
	TTFTMillis        int                  `db:"ttft_ms"`
	DurationMillis    int                  `db:"duration_ms"`
	ClientIP          string               `db:"client_ip"`
	UserAgent         string               `db:"user_agent"`
}

type usagePO struct {
	usageColumns
	Events   cask.JSON[[]usage.RoutingEvent] `db:"routing_events"`
	Findings cask.JSON[[]safety.Finding]     `db:"safety"`
}

func (po usagePO) domain() Usage {
	r := Usage(po.usageColumns)
	r.RoutingEvents = po.Events.V
	r.Safety = po.Findings.V
	return r
}

// InsertUsage writes records in one statement.
func (s *Store) InsertUsage(ctx context.Context, records []Usage) error {
	if len(records) == 0 {
		return nil
	}
	rows := make([]usagePO, len(records))
	for i, u := range records {
		rows[i] = usageRow(u)
	}
	return s.usage.InsertAll(ctx, rows)
}

func usageRow(u Usage) usagePO {
	u = cleanUsage(u)
	u.CreatedAt = u.CreatedAt.UTC()
	return usagePO{usageColumns: usageColumns(u), Events: cask.JSON[[]usage.RoutingEvent]{V: u.RoutingEvents}, Findings: cask.JSON[[]safety.Finding]{V: u.Safety}}
}

// maxRoute bounds the model name logged for a request: clients send it, and
// one that names no route is logged too.
const maxRoute = 512

// cleanUsage returns u with every text and number one that its column
// stores: a value the driver cannot encode fails the whole batch.
func cleanUsage(u Usage) Usage {
	u.Route = u.Route[:min(len(u.Route), maxRoute)]
	for _, s := range []*string{&u.RequestID, &u.KeyID, &u.Route, &u.Provider, &u.Credential, &u.Session, &u.EndUser, &u.Resource, &u.TraceID,
		&u.UpstreamModel, &u.ClientDialect, &u.UpstreamDialect, &u.ErrorKind, &u.ClientIP, &u.UserAgent} {
		*s = cleanText(*s)
	}
	for _, n := range []*int{&u.Status, &u.Attempts, &u.TTFTMillis, &u.DurationMillis} {
		*n = min(max(*n, math.MinInt32), math.MaxInt32) // INTEGER columns
	}
	u.RoutingEvents = slices.Clone(u.RoutingEvents)
	for i := range u.RoutingEvents {
		e := &u.RoutingEvents[i]
		for _, s := range []*string{&e.Action, &e.Reason, &e.Provider, &e.Credential, &e.Model} {
			*s = cleanText(*s)
		}
	}
	u.CostStatus = cmp.Or(u.CostStatus, usage.CostExact)
	if u.Safety == nil {
		u.Safety = []safety.Finding{}
	}
	return u
}

// cleanText drops what PostgreSQL refuses in text: NUL and bytes that are
// not UTF-8. Texts from clients and providers pass through it.
func cleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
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

var groupColumns = map[reports.GroupBy]string{
	reports.ByApplication: "COALESCE(application_id::text, '')",
	reports.ByMember:      "COALESCE(member_id::text, '')",
	reports.ByProject:     "COALESCE(project_id::text, '')",
	reports.ByKey:         "key_id",
	reports.ByRoute:       "route",
	reports.ByProvider:    "provider",
	reports.ByCredential:  "provider || '/' || credential",
	reports.ByModel:       "upstream_model",
	reports.ByDay:         "to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')",
	reports.BySession:     "session",
	reports.ByEndUser:     "end_user",
}

// SummarizeUsage totals requests by a dimension, most expensive first; by
// end user, in the order of their IDs after q.After, at most q.Limit rows.
func (s *Store) SummarizeUsage(ctx context.Context, q reports.UsageQuery) ([]reports.UsageRow, error) {
	col, ok := groupColumns[q.By]
	if !ok {
		return nil, fmt.Errorf("%w %q", reports.ErrBadGroup, q.By)
	}
	split, group := "''", "1"
	if q.Split != "" {
		if split, ok = groupColumns[q.Split]; !ok || q.Split == q.By {
			return nil, fmt.Errorf("%w %q", reports.ErrBadGroup, q.Split)
		}
		group = "1, 2"
	}
	query := "SELECT " + col + " AS grp, " + split + ` AS split, count(*) AS requests,
		count(*) FILTER (WHERE status >= 400 OR status = 0) AS errors,
		COALESCE(sum(input_tokens), 0) AS input_tokens,
		COALESCE(sum(cache_read_tokens), 0) AS cache_read_tokens,
		COALESCE(sum(cache_write_5m_tokens + cache_write_1h_tokens), 0) AS cache_write_tokens,
		COALESCE(sum(output_tokens), 0) AS output_tokens,
		COALESCE(sum(audio_input_tokens + audio_output_tokens), 0) AS audio_tokens,
		COALESCE(sum(audio_seconds), 0) AS audio_seconds,
		COALESCE(sum(characters), 0) AS characters,
		COALESCE(sum(image_input_tokens + image_output_tokens), 0) AS image_tokens,
		COALESCE(sum(output_images), 0) AS output_images,
		COALESCE(sum(web_search_calls), 0) AS web_search_calls,
		COALESCE(sum(cost), 0) AS cost,
		COALESCE(sum(cost) FILTER (WHERE cost_status = 'estimated'), 0) AS estimated_cost,
		count(*) FILTER (WHERE cost_status = 'unknown') AS unknown_requests,
		COALESCE(percentile_disc(0.5) WITHIN GROUP (ORDER BY ttft_ms) FILTER (WHERE ttft_ms > 0), 0) AS ttft_p50_ms,
		COALESCE(percentile_disc(0.5) WITHIN GROUP (ORDER BY duration_ms) FILTER (WHERE status < 400), 0) AS duration_p50_ms,
		COALESCE(percentile_disc(0.95) WITHIN GROUP (ORDER BY duration_ms) FILTER (WHERE status < 400), 0) AS duration_p95_ms
		FROM usage_logs WHERE created_at >= @from AND created_at < @to`
	args := cask.Args{"from": q.From, "to": q.To}
	if q.Application != nil {
		query += " AND application_id = @app"
		args["app"] = *q.Application
	}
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
	if q.EndUsers || q.EndUser != "" {
		query += " AND end_user <> ''" // what the index of end users holds
	}
	if q.EndUser != "" {
		query += " AND end_user = @end_user"
		args["end_user"] = q.EndUser
	}
	if q.Resource != "" {
		query += " AND resource = @resource"
		args["resource"] = q.Resource
	}
	if q.By != reports.ByEndUser {
		query += " GROUP BY " + group + " ORDER BY cost DESC, requests DESC, " + group
		return s.db.List[reports.UsageRow](ctx, query, args)
	}
	if q.After.EndUser != "" {
		args["after"] = q.After.EndUser
		if q.Split == "" {
			query += " AND end_user > @after"
		} else {
			// The first condition starts the index scan at the end user.
			query += " AND end_user >= @after AND (end_user > @after OR " + split + " > @after_split)"
			args["after_split"] = q.After.Split
		}
	}
	// In the order of the index, so that a page reads only its end users.
	query += " GROUP BY " + group + " ORDER BY " + group + " LIMIT @limit"
	args["limit"] = q.Limit
	return s.db.List[reports.UsageRow](ctx, query, args)
}

// isForeignKey reports a PostgreSQL foreign key violation; from version 18
// on, ON DELETE RESTRICT has a state of its own.
func isForeignKey(err error) bool {
	state := sqlState(err)
	return state == "23503" || state == "23001"
}

// sqlState is the SQLSTATE of a PostgreSQL error, or empty.
func sqlState(err error) string {
	state, ok := errors.AsType[interface {
		error
		SQLState() string
	}](err)
	if !ok {
		return ""
	}
	return state.SQLState()
}

// CredentialSpend sums the cost of the requests a provider's credential
// served, by the names the usage log records them under, in n buckets of
// bucket from from: the first sum is of [from, from+bucket). A renamed
// provider or credential starts again from nothing, since the log keeps
// the names it had.
func (s *Store) CredentialSpend(ctx context.Context, provider, credential string, from time.Time, bucket time.Duration, n int) ([]toll.Amount, error) {
	out := make([]toll.Amount, n)
	if n <= 0 || bucket <= 0 {
		return out, nil
	}
	rows, err := s.db.List[struct {
		Bucket int         `db:"bucket"`
		Cost   toll.Amount `db:"cost"`
	}](ctx, `SELECT floor(extract(epoch FROM created_at - @from) / @secs)::int AS bucket, sum(cost)::bigint AS cost
		FROM usage_logs WHERE provider = @provider AND credential = @credential AND cost > 0
		AND created_at >= @from AND created_at < @to GROUP BY 1`,
		cask.Args{"provider": provider, "credential": credential, "from": from.UTC(), "to": from.Add(time.Duration(n) * bucket).UTC(),
			"secs": bucket.Seconds()})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Bucket >= 0 && r.Bucket < n {
			out[r.Bucket] += r.Cost
		}
	}
	return out, nil
}
