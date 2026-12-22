package persistence

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	appmcp "github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/mcp"
	"github.com/luminyra/weir/internal/domain/safety"
)

type mcpServerPO struct {
	ID            uuid.UUID `db:"id,pk"`
	Name          string    `db:"name"`
	Description   string    `db:"description"`
	URL           string    `db:"url"`
	Enabled       bool      `db:"enabled"`
	Token         string    `db:"token"`
	Headers       string    `db:"headers"`
	TimeoutMillis int       `db:"timeout_ms"`
	MaxResult     int64     `db:"max_result_bytes"`
	RPM           int       `db:"rpm"`
	LogArguments  bool      `db:"log_arguments"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

func (s *Store) mcpServerDomain(po mcpServerPO) (mcp.Server, error) {
	owner := po.ID.String()
	token, err := s.keys.OpenString(po.Token, owner)
	if err != nil {
		return mcp.Server{}, err
	}
	headers, err := s.keys.OpenString(po.Headers, owner)
	if err != nil {
		return mcp.Server{}, err
	}
	out := mcp.Server{ID: po.ID, Name: po.Name, Description: po.Description, URL: po.URL, Enabled: po.Enabled, Token: token,
		TimeoutMillis: po.TimeoutMillis, MaxResult: po.MaxResult, RPM: po.RPM, LogArguments: po.LogArguments, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
	if headers != "" {
		if err := json.Unmarshal([]byte(headers), &out.Headers); err != nil {
			return mcp.Server{}, errors.New("the headers of MCP server " + po.Name + " cannot be read")
		}
	}
	return out, nil
}

func (s *Store) mcpServerRow(m *mcp.Server) (mcpServerPO, error) {
	owner := m.ID.String()
	headers := ""
	if len(m.Headers) > 0 {
		b, err := json.Marshal(m.Headers, json.Deterministic(true))
		if err != nil {
			return mcpServerPO{}, err
		}
		headers = string(b)
	}
	return mcpServerPO{ID: m.ID, Name: m.Name, Description: m.Description, URL: m.URL, Enabled: m.Enabled,
		Token: s.keys.SealString(m.Token, owner), Headers: s.keys.SealString(headers, owner), TimeoutMillis: m.TimeoutMillis, MaxResult: m.MaxResult,
		RPM: m.RPM, LogArguments: m.LogArguments, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}, nil
}

// MCPServers lists the MCP servers by name, with their secrets.
func (s *Store) MCPServers(ctx context.Context) ([]mcp.Server, error) {
	rows, err := s.db.List[mcpServerPO](ctx, "SELECT * FROM mcp_servers ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	out := make([]mcp.Server, 0, len(rows))
	for _, po := range rows {
		m, err := s.mcpServerDomain(po)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// MCPServersPage lists MCP servers by name, with their secrets.
func (s *Store) MCPServersPage(ctx context.Context, q page.Query) (page.Page[mcp.Server], error) {
	return findPage(ctx, s.mcpServers, nil, "name", q, s.mcpServerDomain)
}

// MCPServer returns an MCP server by ID.
func (s *Store) MCPServer(ctx context.Context, id uuid.UUID) (mcp.Server, error) {
	po, err := s.mcpServers.Get(ctx, id)
	if err != nil {
		return mcp.Server{}, mapErr(err)
	}
	return s.mcpServerDomain(po)
}

// MCPServerByName returns an MCP server by name.
func (s *Store) MCPServerByName(ctx context.Context, name string) (mcp.Server, error) {
	po, err := s.db.Get[mcpServerPO](ctx, "SELECT * FROM mcp_servers WHERE lower(name) = lower(@name)", cask.Args{"name": name})
	if err != nil {
		return mcp.Server{}, mapErr(err)
	}
	return s.mcpServerDomain(po)
}

// CreateMCPServer inserts m, setting its ID and times.
func (s *Store) CreateMCPServer(ctx context.Context, m *mcp.Server) error {
	m.ID = uuid.NewV7()
	m.CreatedAt = s.stamp()
	m.UpdatedAt = m.CreatedAt
	po, err := s.mcpServerRow(m)
	if err != nil {
		return err
	}
	return mapErr(s.mcpServers.Insert(ctx, &po))
}

// UpdateMCPServer writes m, sealing its secrets again.
func (s *Store) UpdateMCPServer(ctx context.Context, m *mcp.Server) error {
	m.UpdatedAt = s.stamp()
	po, err := s.mcpServerRow(m)
	if err != nil {
		return err
	}
	return mapErr(s.mcpServers.Update(ctx, &po, &po.Name, &po.Description, &po.URL, &po.Enabled, &po.Token, &po.Headers, &po.TimeoutMillis,
		&po.MaxResult, &po.RPM, &po.LogArguments, &po.UpdatedAt))
}

// DeleteMCPServer deletes an MCP server and its grants.
func (s *Store) DeleteMCPServer(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.mcpServers.Delete(ctx, id))
}

// resealMCPServers seals again the secrets sealed with an old key.
func (s *Store) resealMCPServers(ctx context.Context) (int, error) {
	rows, err := s.db.List[mcpServerPO](ctx, "SELECT * FROM mcp_servers")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, po := range rows {
		if !s.keys.StaleString(po.Token) && !s.keys.StaleString(po.Headers) {
			continue
		}
		m, err := s.mcpServerDomain(po)
		if err != nil {
			return n, err
		}
		row, err := s.mcpServerRow(&m)
		if err != nil {
			return n, err
		}
		changed, err := s.mcpServers.UpdateWhere(ctx, cask.Args{"id": po.ID, "token": po.Token, "headers": po.Headers},
			cask.Args{"token": row.Token, "headers": row.Headers})
		if err != nil {
			return n, err
		}
		n += int(changed)
	}
	return n, nil
}

type mcpGrantPO struct {
	Server      uuid.UUID           `db:"server_id,pk"`
	Application uuid.UUID           `db:"application_id,pk"`
	Tools       cask.JSON[[]string] `db:"tools"`
	CreatedAt   time.Time           `db:"created_at"`
	UpdatedAt   time.Time           `db:"updated_at"`
}

func (po mcpGrantPO) domain() mcp.Grant {
	return mcp.Grant{Server: po.Server, Application: po.Application, Tools: po.Tools.V, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

// MCPGrants lists every grant of MCP tools.
func (s *Store) MCPGrants(ctx context.Context) ([]mcp.Grant, error) {
	rows, err := s.db.List[mcpGrantPO](ctx, "SELECT * FROM mcp_grants")
	return mapRows(rows, mcpGrantPO.domain), err
}

// MCPServerGrants lists the grants of one server, the oldest first.
func (s *Store) MCPServerGrants(ctx context.Context, server uuid.UUID) ([]mcp.Grant, error) {
	rows, err := s.db.List[mcpGrantPO](ctx, "SELECT * FROM mcp_grants WHERE server_id = @server ORDER BY created_at, application_id", cask.Args{"server": server})
	return mapRows(rows, mcpGrantPO.domain), err
}

// PutMCPGrant sets the tools of a server granted to an application.
func (s *Store) PutMCPGrant(ctx context.Context, g *mcp.Grant) error {
	po, err := s.db.Get[mcpGrantPO](ctx, `INSERT INTO mcp_grants (server_id, application_id, tools, created_at, updated_at)
		VALUES (@server, @application, @tools, @now, @now)
		ON CONFLICT (server_id, application_id) DO UPDATE SET tools = EXCLUDED.tools, updated_at = EXCLUDED.updated_at RETURNING *`,
		cask.Args{"server": g.Server, "application": g.Application, "tools": cask.JSON[[]string]{V: g.Tools}, "now": s.stamp()})
	if isForeignKey(err) {
		return domain.ErrNotFound // deleted a moment ago
	}
	if err != nil {
		return mapErr(err)
	}
	*g = po.domain()
	return nil
}

// DeleteMCPGrant takes a server away from an application.
func (s *Store) DeleteMCPGrant(ctx context.Context, server, application uuid.UUID) error {
	res, err := s.db.Exec(ctx, "DELETE FROM mcp_grants WHERE server_id = @server AND application_id = @application", cask.Args{"server": server, "application": application})
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, domain.ErrNotFound)
	}
	return nil
}

type mcpCallPO struct {
	ID             uuid.UUID                   `db:"id,pk"`
	CreatedAt      time.Time                   `db:"created_at"`
	ApplicationID  *uuid.UUID                  `db:"application_id"`
	MemberID       *uuid.UUID                  `db:"member_id"`
	KeyID          string                      `db:"key_id"`
	Server         string                      `db:"server"`
	Tool           string                      `db:"tool"`
	Outcome        string                      `db:"outcome"`
	RequestBytes   int64                       `db:"request_bytes"`
	ResultBytes    int64                       `db:"result_bytes"`
	DurationMillis int                         `db:"duration_ms"`
	TraceID        string                      `db:"trace_id"`
	ClientIP       string                      `db:"client_ip"`
	UserAgent      string                      `db:"user_agent"`
	Arguments      string                      `db:"arguments"`
	Safety         cask.JSON[[]safety.Finding] `db:"safety"`
}

func (po mcpCallPO) domain() mcp.Call {
	c := mcp.Call{ID: po.ID, CreatedAt: po.CreatedAt, ApplicationID: po.ApplicationID, MemberID: po.MemberID, KeyID: po.KeyID, Server: po.Server,
		Tool: po.Tool, Outcome: po.Outcome, RequestBytes: po.RequestBytes, ResultBytes: po.ResultBytes, DurationMillis: po.DurationMillis,
		TraceID: po.TraceID, ClientIP: po.ClientIP, UserAgent: po.UserAgent, Safety: po.Safety.V}
	if po.Arguments != "" {
		c.Arguments = jsontext.Value(po.Arguments)
	}
	return c
}

// InsertMCPCalls writes calls to the log and records when their keys were
// used.
func (s *Store) InsertMCPCalls(ctx context.Context, calls []mcp.Call) error {
	if len(calls) == 0 {
		return nil
	}
	rows := make([]mcpCallPO, len(calls))
	var keys []string
	var latest time.Time
	for i, c := range calls {
		if c.Safety == nil {
			c.Safety = []safety.Finding{}
		}
		rows[i] = mcpCallPO{ID: c.ID, CreatedAt: c.CreatedAt.UTC(), ApplicationID: c.ApplicationID, MemberID: c.MemberID, KeyID: cleanText(c.KeyID),
			Server: c.Server, Tool: cleanText(c.Tool), Outcome: c.Outcome, RequestBytes: c.RequestBytes, ResultBytes: c.ResultBytes,
			DurationMillis: min(max(c.DurationMillis, 0), math.MaxInt32), TraceID: cleanText(c.TraceID), ClientIP: cleanText(c.ClientIP),
			UserAgent: cleanText(c.UserAgent), Arguments: cleanText(string(c.Arguments)), Safety: cask.JSON[[]safety.Finding]{V: c.Safety}}
		if c.KeyID != "" && !strings.ContainsRune(c.KeyID, 0) {
			keys = append(keys, c.KeyID)
		}
		if c.CreatedAt.After(latest) {
			latest = c.CreatedAt
		}
	}
	return s.Tx(ctx, func(ctx context.Context) error {
		if err := s.mcpCalls.InsertAll(ctx, rows); err != nil {
			return err
		}
		return s.TouchKeys(ctx, keys, latest)
	})
}

// MCPCallsPage lists the calls f selects, newest first.
func (s *Store) MCPCallsPage(ctx context.Context, f appmcp.CallFilter, q page.Query) (page.Page[mcp.Call], error) {
	filter := struct {
		ApplicationID *uuid.UUID `db:"application_id"`
		MemberID      *uuid.UUID `db:"member_id"`
		Server        *string    `db:"server"`
		Outcome       *string    `db:"outcome"`
	}{ApplicationID: f.Application, MemberID: f.Member}
	if f.Server != "" {
		filter.Server = &f.Server
	}
	if f.Outcome != "" {
		filter.Outcome = &f.Outcome
	}
	return findPage(ctx, s.mcpCalls, filter, "-created_at", q, plain(mcpCallPO.domain))
}

// SweepMCPCalls deletes the calls older than before.
func (s *Store) SweepMCPCalls(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.Exec(ctx, "DELETE FROM mcp_calls WHERE created_at < @before", cask.Args{"before": before.UTC()})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CallSink stores calls. *Store implements it.
type CallSink interface {
	InsertMCPCalls(ctx context.Context, calls []mcp.Call) error
}

const (
	callBuffer = 10000
	callBatch  = 200
)

// CallWriter writes the call log in batches. Record never blocks; Run
// writes.
type CallWriter struct {
	sink   CallSink
	logger *slog.Logger
	every  time.Duration
	ch     chan mcp.Call
}

// NewCallWriter returns a writer to sink.
func NewCallWriter(sink CallSink, logger *slog.Logger) *CallWriter {
	return &CallWriter{sink: sink, logger: logger, every: time.Second, ch: make(chan mcp.Call, callBuffer)}
}

// Record queues a call, or drops it when too many wait.
func (w *CallWriter) Record(c mcp.Call) {
	select {
	case w.ch <- c:
	default:
		w.logger.Warn("MCP call log full; a call is not logged", slog.String("server", c.Server), slog.String("trace_id", c.TraceID))
	}
}

// Run writes calls until ctx ends, then writes what is left, for up to
// ten seconds. While the database fails, calls wait in the buffer.
func (w *CallWriter) Run(ctx context.Context) error {
	tick := time.NewTicker(w.every)
	defer tick.Stop()
	var batch []mcp.Call
	// flush writes what waits and reports whether it could.
	flush := func(ctx context.Context) bool {
		for {
			for len(batch) < callBatch && len(w.ch) > 0 {
				batch = append(batch, <-w.ch)
			}
			if len(batch) == 0 {
				return true
			}
			if err := w.sink.InsertMCPCalls(ctx, batch); err != nil {
				if refusesData(err) {
					w.logger.ErrorContext(ctx, "MCP calls not logged: the database refuses them", slog.Int("calls", len(batch)), slog.Any("error", err))
					batch = batch[:0]
					continue
				}
				w.logger.ErrorContext(ctx, "cannot write the MCP call log", slog.Int("calls", len(batch)), slog.Any("error", err))
				return false
			}
			batch = batch[:0]
		}
	}
	for {
		select {
		case <-tick.C:
			flush(ctx)
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if !flush(last) {
				w.logger.Error("MCP calls lost at shutdown", slog.Int("calls", len(batch)+len(w.ch)))
			}
			return nil
		}
	}
}
