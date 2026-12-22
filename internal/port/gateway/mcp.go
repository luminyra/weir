package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/dock"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	appmcp "github.com/luminyra/weir/internal/application/mcp"
	appsafety "github.com/luminyra/weir/internal/application/safety"
	"github.com/luminyra/weir/internal/domain/mcp"
	"github.com/luminyra/weir/internal/domain/safety"
	"github.com/luminyra/weir/internal/domain/usage"
)

// maxMCPBody bounds a request to the MCP endpoint, and mcpPage the tools
// in one page of a list.
const (
	maxMCPBody = 4 << 20
	mcpPage    = 500
)

// MCPOptions configure the MCP endpoint.
type MCPOptions struct {
	// Catalog holds the servers, their tools and who may use them.
	Catalog *appmcp.Catalog
	// Record takes the calls for the call log; it must not block. nil
	// drops them.
	Record func(mcp.Call)
}

// mcpGateway serves the tools of the registered MCP servers as one server.
// dock speaks the protocol with the clients. It is rebuilt when the
// catalog changes, and holds every tool; which of them a caller sees is
// decided for each request.
type mcpGateway struct {
	g *Gateway
	o MCPOptions

	mu      sync.Mutex
	version uint64
	server  *dock.Server
}

// mcpCaller is who sent a request, for the tool calls in it.
type mcpCaller struct {
	*Principal
	ip, userAgent string
}

type mcpCallerKey struct{}

func callerOf(ctx context.Context) mcpCaller {
	c, _ := ctx.Value(mcpCallerKey{}).(mcpCaller)
	return c
}

// mcpIdentity tells dock the caller that serve authenticated.
type mcpIdentity struct{}

func (mcpIdentity) Principal(ctx context.Context) (dock.Principal, error) {
	c := callerOf(ctx)
	if c.Principal == nil {
		return dock.Principal{}, dock.ErrUnauthenticated
	}
	return dock.Principal{Subject: c.Key.ID, Tenant: c.Application.ID.String()}, nil
}

func (mcpIdentity) Context(ctx context.Context, _ dock.Principal) context.Context { return ctx }

// sameOrigin reports whether a request comes from no other site's page: a
// browser names the page's origin.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func (m *mcpGateway) serve(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		mcpRefuse(w, http.StatusForbidden, "requests from the pages of other sites are refused")
		return
	}
	p, err := m.g.Authenticate(r)
	switch {
	case errors.Is(err, ErrUnavailable):
		w.Header().Set("Retry-After", "1")
		mcpRefuse(w, http.StatusServiceUnavailable, "keys cannot be checked right now")
		return
	case err != nil:
		w.Header().Set("WWW-Authenticate", "Bearer")
		mcpRefuse(w, http.StatusUnauthorized, "invalid API key")
		return
	}
	ctx := context.WithValue(r.Context(), mcpCallerKey{}, mcpCaller{p, clientIP(r), truncate(r.UserAgent(), 256)})
	if r.Method == http.MethodPost {
		m.o.Catalog.Ensure(ctx, p.Application.ID)
	}
	srv, err := m.current()
	if err != nil {
		m.g.o.Logger.ErrorContext(ctx, "cannot serve MCP", slog.Any("error", err))
		mcpRefuse(w, http.StatusInternalServerError, "internal error")
		return
	}
	// serve checked the origin against the host the client named; dock's
	// check is for servers that only listen on localhost and would refuse
	// what a reverse proxy on this machine passes on.
	r = r.Clone(ctx)
	r.Host = "localhost"
	r.Header.Del("Origin")
	srv.ServeHTTP(w, r)
}

func mcpRefuse(w http.ResponseWriter, status int, message string) {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": dock.CodeInvalidRequest, "message": message}},
		json.Deterministic(true))
	writeJSON(w, status, b)
}

// current returns the server of the catalog's tools as they are now.
func (m *mcpGateway) current() (*dock.Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != nil && m.version == m.o.Catalog.Version() {
		return m.server, nil
	}
	version, offers := m.o.Catalog.Offers()
	byName := make(map[string]appmcp.Offer, len(offers))
	srv, err := dock.NewServer(dock.Options{
		Name: "weir", Version: m.g.o.Version, Identity: mcpIdentity{}, PageSize: mcpPage, MaxBodyBytes: min(maxMCPBody, m.g.o.MaxBodyBytes), Logger: m.g.o.Logger,
		Instructions: "The tools of several servers. A tool's name begins with its server's, followed by two underscores.",
		Visible: func(ctx context.Context, _ dock.Principal, t dock.Tool) bool {
			o, ok := byName[t.Name()]
			if !ok {
				return false
			}
			_, ok = m.o.Catalog.Allowed(callerOf(ctx).Application.ID, o.Server, o.Tool.Name)
			return ok
		},
		Observer: m.observe,
	})
	if err != nil {
		return nil, err
	}
	for _, o := range offers {
		spec := dock.Spec{Title: o.Title, Description: o.Description, Input: o.Input, Output: o.Output, Timeout: o.Timeout,
			Annotations: dock.Annotations{Title: o.Annotations.Title, ReadOnly: hint(o.Annotations.ReadOnly), Destructive: hint(o.Annotations.Destructive),
				Idempotent: hint(o.Annotations.Idempotent), OpenWorld: hint(o.Annotations.OpenWorld)}}
		if err := srv.Add(dock.NewTool(o.Name, spec, func(ctx context.Context, args jsontext.Value) (*dock.Result, error) { return m.call(ctx, o, args) })); err != nil {
			m.g.o.Logger.Warn("MCP tool left out", slog.String("tool", o.Name), slog.Any("error", err))
			continue
		}
		byName[o.Name] = o
	}
	m.server, m.version = srv, version
	return srv, nil
}

func hint(v *bool) dock.Hint {
	switch {
	case v == nil:
		return dock.Unset
	case *v:
		return dock.Yes
	}
	return dock.No
}

// newCall begins the record of a call.
func (m *mcpGateway) newCall(ctx context.Context, server, tool string) (mcp.Call, mcpCaller) {
	c := callerOf(ctx)
	rec := mcp.Call{ID: uuid.NewV7(), CreatedAt: m.g.o.now(), Server: server, Tool: tool, ClientIP: c.ip, UserAgent: c.userAgent}
	if c.Principal != nil {
		rec.KeyID, rec.ApplicationID, rec.MemberID = c.Key.ID, &c.Application.ID, &c.Member.ID
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		rec.TraceID = sc.TraceID().String()
	}
	return rec, c
}

func (m *mcpGateway) record(ctx context.Context, rec mcp.Call) {
	m.g.o.Metrics.mcpCall(ctx, rec)
	if m.o.Record != nil {
		m.o.Record(rec)
	}
}

// observe records the calls that never reached call, as long as the key
// has requests left, so that they cannot flood the log.
func (m *mcpGateway) observe(ctx context.Context, e dock.Event) {
	var outcome string
	switch e.Outcome {
	case dock.OutcomeUnknownTool:
		outcome = mcp.OutcomeUnknownTool
	case dock.OutcomeInvalid:
		outcome = mcp.OutcomeInvalid
	case dock.OutcomePanic:
		outcome = mcp.OutcomeError
	default:
		return
	}
	server := m.o.Catalog.ServerOf(e.Tool)
	tool := truncate(e.Tool, 128)
	if server != "" {
		tool = strings.TrimPrefix(tool, server+mcp.Separator)
	}
	rec, c := m.newCall(ctx, server, tool)
	if c.Principal == nil || (outcome != mcp.OutcomeError && !m.g.limit(ctx, c.Key)) {
		return
	}
	rec.Outcome, rec.DurationMillis = outcome, int(e.Duration.Milliseconds())
	m.record(ctx, rec)
}

// call passes one tool call on to its server. What it returns as an error
// result is for the model to read; an error is one of ctx's.
func (m *mcpGateway) call(ctx context.Context, o appmcp.Offer, args jsontext.Value) (*dock.Result, error) {
	name, _, _ := strings.Cut(o.Name, mcp.Separator)
	start := time.Now()
	ctx, span := m.g.tracer.Start(ctx, "mcp.call "+o.Name, trace.WithAttributes(attribute.String("mcp.method.name", "tools/call"),
		attribute.String("gen_ai.operation.name", "execute_tool"), attribute.String("gen_ai.tool.name", o.Name), attribute.String("weir.mcp.server", name)))
	defer span.End()
	rec, c := m.newCall(ctx, name, o.Tool.Name)
	rec.RequestBytes = int64(len(args))
	res, err := m.forward(ctx, o, c, &rec, args)
	rec.DurationMillis = int(time.Since(start).Milliseconds())
	span.SetAttributes(attribute.String("weir.mcp.outcome", rec.Outcome))
	switch rec.Outcome {
	case mcp.OutcomeUpstreamError, mcp.OutcomeTimeout, mcp.OutcomeError:
		span.SetStatus(codes.Error, rec.Outcome)
	}
	m.record(ctx, rec)
	return res, err
}

func (m *mcpGateway) forward(ctx context.Context, o appmcp.Offer, c mcpCaller, rec *mcp.Call, args jsontext.Value) (*dock.Result, error) {
	refuse := func(outcome, message string) (*dock.Result, error) {
		rec.Outcome = outcome
		return dock.ErrorResult(message), nil
	}
	// The grant may have changed since the server was built.
	s, ok := m.o.Catalog.Allowed(c.Application.ID, o.Server, o.Tool.Name)
	if !ok {
		return refuse(mcp.OutcomeUnknownTool, "this tool is no longer available")
	}
	if !m.g.limit(ctx, c.Key) {
		return refuse(mcp.OutcomeRateLimited, "the key's limit of requests a minute is reached; try again later")
	}
	if !m.g.admit(ctx, "mcp:"+s.ID.String(), s.RPM) {
		return refuse(mcp.OutcomeRateLimited, "this server's limit of calls a minute is reached; try again later")
	}
	engines, ok := m.g.State().Policies(c.Application.SafetyPolicy, nil)
	if !ok {
		return refuse(mcp.OutcomeError, "the content policy of this call cannot be applied right now")
	}
	var found usage.Record
	content := &contentGuard{g: m.g, rec: &found, engines: engines}
	defer func() { rec.Safety = found.Safety }()

	guard := appsafety.NewGuard(safety.StageRequest, engines)
	checked, err := guard.Arguments(string(args))
	content.found(ctx, guard.Findings())
	if err != nil {
		return refuse(mcp.OutcomeContentBlocked, "a content policy blocks the arguments of this call")
	}
	args = jsontext.Value(checked)
	if s.LogArguments && len(args) <= mcp.MaxLoggedArguments {
		rec.Arguments = args
	}

	res, err := m.o.Catalog.Client().Call(ctx, s, c.Application.ID.String(), o.Tool, args, func(done, total float64) { dock.Progress(ctx, done, total, "") })
	if err != nil {
		if refusal, ok := errors.AsType[interface {
			error
			Refusal() string
		}](err); ok {
			// Its words are the server's answer.
			res = mcp.Result{IsError: true, Content: []mcp.Content{{Type: "text", Text: "the server refused the call: " + truncate(refusal.Refusal(), 4096)}}}
			rec.Outcome = mcp.OutcomeUpstreamError
		} else {
			return m.failed(ctx, o, rec, err)
		}
	}
	rec.ResultBytes = res.Bytes
	out, err := checkResult(ctx, content, res)
	if err != nil {
		return refuse(mcp.OutcomeContentBlocked, "a content policy blocks the result of this call")
	}
	switch {
	case rec.Outcome != "":
	case res.IsError:
		rec.Outcome = mcp.OutcomeToolError
	default:
		rec.Outcome = mcp.OutcomeOK
	}
	return out, nil
}

// failed answers a call that got no result.
func (m *mcpGateway) failed(ctx context.Context, o appmcp.Offer, rec *mcp.Call, err error) (*dock.Result, error) {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		rec.Outcome = mcp.OutcomeTimeout
	case ctx.Err() != nil:
		rec.Outcome = mcp.OutcomeCanceled
		return nil, err
	default:
		rec.Outcome = mcp.OutcomeUpstreamError
	}
	m.g.o.Logger.WarnContext(ctx, "MCP call failed", slog.String("tool", o.Name), slog.String("outcome", rec.Outcome), slog.Any("error", err))
	if rec.Outcome == mcp.OutcomeTimeout {
		return nil, err // dock says so
	}
	return dock.ErrorResult("the server of this tool did not answer properly; an administrator can find the reason in weir's log"), nil
}

// checkResult applies the content policies to the texts of a result.
func checkResult(ctx context.Context, content *contentGuard, res mcp.Result) (*dock.Result, error) {
	out := &dock.Result{IsError: res.IsError, Structured: res.Structured}
	guard := appsafety.NewGuard(safety.StageResponse, content.engines)
	for _, c := range res.Content {
		text, err := guard.Text(c.Text)
		if err != nil {
			content.found(ctx, guard.Findings())
			return nil, err
		}
		out.Content = append(out.Content, dock.Content{Type: c.Type, Text: text, Data: c.Data, MIMEType: c.MIMEType})
	}
	findings := guard.Findings()
	if len(res.Structured) > 0 {
		// Usually the text once more: a match counts once.
		again := appsafety.NewGuard(safety.StageResponse, content.engines)
		s, err := again.Arguments(string(res.Structured))
		if len(findings) == 0 || err != nil {
			findings = again.Findings()
		}
		if err != nil {
			content.found(ctx, findings)
			return nil, err
		}
		out.Structured = jsontext.Value(s)
	}
	content.found(ctx, findings)
	return out, nil
}
