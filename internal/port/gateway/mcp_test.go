package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dock"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/luminyra/weir/internal/adapter/mcpclient"
	appmcp "github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/domain/mcp"
	"github.com/luminyra/weir/internal/domain/safety"
)

// mcpEnv is a gateway with MCP servers.
type mcpEnv struct {
	*env
	catalog *appmcp.Catalog
	client  *mcpclient.Client
	servers []mcp.Server
	grants  []mcp.Grant
	logs    bytes.Buffer
	metrics *sdkmetric.ManualReader

	mu    sync.Mutex
	calls []mcp.Call
}

func newMCPEnv(t *testing.T, configure ...func(*Options)) *mcpEnv {
	t.Helper()
	m := &mcpEnv{metrics: sdkmetric.NewManualReader(), servers: make([]mcp.Server, 0, 8)} // add returns pointers into servers
	var err error
	if m.client, err = mcpclient.New(mcpclient.Config{Version: "test", MaxResultBytes: 1 << 20, AllowPrivateNetworks: true}); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(&m.logs, nil))
	m.catalog = appmcp.NewCatalog(appmcp.CatalogConfig{Client: m.client, Timeout: 5 * time.Second, Logger: logger})
	metrics, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(m.metrics)))
	if err != nil {
		t.Fatal(err)
	}
	m.env = newEnv(t, nil, nil, append([]func(*Options){func(o *Options) {
		o.Logger, o.Metrics = logger, metrics
		o.MCP = &MCPOptions{Catalog: m.catalog, Record: func(c mcp.Call) {
			m.mu.Lock()
			m.calls = append(m.calls, c)
			m.mu.Unlock()
		}}
	}}, configure...)...)
	m.keys.app = uuid.NewV7()
	m.keyRec.ApplicationID = m.keys.app
	m.setKey(m.keyRec)
	return m
}

func (m *mcpEnv) last() mcp.Call {
	m.t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.calls) == 0 {
		m.t.Fatal("no call logged")
	}
	return m.calls[len(m.calls)-1]
}

func (m *mcpEnv) logged() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// add registers a server with the tools of a dock server.
func (m *mcpEnv) add(name string, change func(*mcp.Server), granted []string, tools ...dock.Tool) *mcp.Server {
	m.t.Helper()
	srv, err := dock.NewServer(dock.Options{Identity: dock.Static(dock.Principal{Subject: "weir"}), Logger: slog.New(slog.DiscardHandler)})
	if err == nil {
		err = srv.Add(tools...)
	}
	if err != nil {
		m.t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer upstream-secret" {
			w.WriteHeader(401)
			return
		}
		srv.ServeHTTP(w, r)
	}))
	m.t.Cleanup(up.Close)
	s := mcp.Server{ID: uuid.NewV7(), Name: name, URL: up.URL, Enabled: true, Token: "upstream-secret", UpdatedAt: time.Now()}
	if change != nil {
		change(&s)
	}
	m.servers = append(m.servers, s)
	if granted != nil {
		m.grants = append(m.grants, mcp.Grant{Server: s.ID, Application: m.keys.app, Tools: granted})
	}
	m.catalog.Apply(m.servers, m.grants)
	return &m.servers[len(m.servers)-1]
}

// self is weir as an MCP server that the key calls.
func (m *mcpEnv) self(key string) mcp.Server {
	return mcp.Server{ID: uuid.NewV7(), Name: "weir", URL: m.srv.URL + "/mcp", Token: key, UpdatedAt: time.Now()}
}

func (m *mcpEnv) list(key string) []string {
	m.t.Helper()
	l, err := m.client.Tools(m.t.Context(), m.self(key))
	if err != nil {
		m.t.Fatal(err)
	}
	names := []string{}
	for _, t := range l.Tools {
		names = append(names, t.Name)
	}
	return names
}

func (m *mcpEnv) call(tool, args string) (mcp.Result, error) {
	return m.client.Call(m.t.Context(), m.self(m.key), "", mcp.Tool{Name: tool}, jsontext.Value(args), func(float64, float64) {})
}

func text(r mcp.Result) string {
	if len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].Text
}

var anyObject = dock.MustParseSchema(`{"type":"object"}`)

func echo(name string) dock.Tool {
	return dock.NewTool(name, dock.Spec{Title: "Echo", Description: "Says it again.", Input: anyObject, Annotations: dock.Annotations{ReadOnly: dock.Yes}},
		func(_ context.Context, in jsontext.Value) (string, error) { return string(in), nil })
}

func TestMCP(t *testing.T) {
	m := newMCPEnv(t)
	m.add("docs", nil, []string{"search"}, echo("search"), echo("delete"))
	notes := m.add("notes", func(s *mcp.Server) { s.LogArguments = true }, []string{"*"}, echo("a__b"),
		dock.NewTool("fail", dock.Spec{Input: anyObject}, func(context.Context, jsontext.Value) (string, error) { return "", dock.Fail("no such note") }))
	m.add("other", nil, nil, echo("secret"))
	m.add("off", func(s *mcp.Server) { s.Enabled = false }, []string{"*"}, echo("x"))

	if got, want := m.list(m.key), []string{"docs__search", "notes__a__b", "notes__fail"}; !slices.Equal(got, want) {
		t.Fatalf("tools %v, want %v", got, want)
	}
	// Integers beyond 2^53 survive.
	r, err := m.call("docs__search", `{"id":9007199254740993,"q":"x"}`)
	if err != nil || r.IsError || text(r) != `{"id":9007199254740993,"q":"x"}` {
		t.Fatalf("%+v %v", r, err)
	}
	c := m.last()
	if c.Server != "docs" || c.Tool != "search" || c.Outcome != mcp.OutcomeOK || c.KeyID != m.keyRec.ID || *c.ApplicationID != m.keys.app ||
		*c.MemberID != m.member.ID || c.RequestBytes == 0 || c.ResultBytes == 0 || c.Arguments != nil || c.ClientIP != "127.0.0.1" {
		t.Errorf("logged %+v", c)
	}
	if r, err = m.call("notes__a__b", `{"n":1}`); err != nil || r.IsError {
		t.Errorf("%+v %v", r, err)
	}
	if c = m.last(); c.Tool != "a__b" || string(c.Arguments) != `{"n":1}` {
		t.Errorf("logged %+v", c)
	}
	if r, err = m.call("notes__fail", `{}`); err != nil || !r.IsError || text(r) != "no such note" || m.last().Outcome != mcp.OutcomeToolError {
		t.Errorf("%+v %v %+v", r, err, m.last())
	}

	// A tool that is not granted is one that does not exist.
	for _, tool := range []string{"docs__delete", "other__secret", "off__x", "docs__nope", "nope"} {
		_, err := m.call(tool, `{}`)
		e, ok := errors.AsType[*mcpclient.Error](err)
		if !ok || e.Code != dock.CodeInvalidParams || m.last().Outcome != mcp.OutcomeUnknownTool {
			t.Errorf("%s: %v, logged %+v", tool, err, m.last())
		}
	}

	// Changes count from the next request, for tools known already.
	m.grants = m.grants[1:]
	m.catalog.Apply(m.servers, m.grants)
	if got := m.list(m.key); slices.Contains(got, "docs__search") {
		t.Errorf("revoked tools still listed: %v", got)
	}
	if _, err := m.call("docs__search", `{}`); err == nil {
		t.Error("revoked tool called")
	}
	notes.Enabled = false
	m.catalog.Apply(m.servers, m.grants)
	if got := m.list(m.key); len(got) != 0 {
		t.Errorf("tools of a server turned off: %v", got)
	}

	var rm metricdata.ResourceMetrics
	if err := m.metrics.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(rm.ScopeMetrics); !strings.Contains(s, "weir.mcp.calls") || strings.Contains(s, "nope") {
		t.Errorf("metrics %s", s)
	}
}

func TestMCPAccess(t *testing.T) {
	m := newMCPEnv(t)
	m.add("docs", nil, []string{"*"}, echo("search"))
	send := func(method, key string, header map[string]string, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, m.srv.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		for k, v := range header {
			req.Header.Set(k, v)
			if k == "Host" {
				req.Host = v
			}
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if r := send("POST", "", nil, list); r.StatusCode != 401 || r.Header.Get("WWW-Authenticate") == "" {
		t.Errorf("no key: %d", r.StatusCode)
	}
	if r := send("POST", "weir_no_such", nil, list); r.StatusCode != 401 {
		t.Errorf("unknown key: %d", r.StatusCode)
	}
	if r := send("POST", m.key, map[string]string{"Origin": "https://evil.example.com"}, list); r.StatusCode != 403 {
		t.Errorf("another site's page: %d", r.StatusCode)
	}
	if r := send("POST", m.key, map[string]string{"Host": "weir.example.com", "Origin": "https://weir.example.com"}, list); r.StatusCode != 200 {
		t.Errorf("behind a reverse proxy: %d", r.StatusCode)
	}
	if r := send("GET", m.key, nil, ""); r.StatusCode != 405 {
		t.Errorf("GET: %d", r.StatusCode)
	}
	if r := send("POST", m.key, nil, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"`+strings.Repeat("a", maxMCPBody)+`"}}`); r.StatusCode != 413 {
		t.Errorf("too large: %d", r.StatusCode)
	}
	// A client of an earlier revision, with a handshake.
	r := send("POST", m.key, nil, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || !strings.Contains(string(b), `"2025-06-18"`) {
		t.Errorf("initialize: %d %s", r.StatusCode, b)
	}
	r = send("POST", m.key, map[string]string{"MCP-Protocol-Version": "2025-06-18"}, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"docs__search","arguments":{"q":1}}}`)
	b, _ = io.ReadAll(r.Body)
	if r.StatusCode != 200 || !strings.Contains(string(b), `{\"q\":1}`) {
		t.Errorf("call: %d %s", r.StatusCode, b)
	}
	m.keys.mu.Lock()
	m.keys.err = errors.New("no database")
	m.keys.mu.Unlock()
	m.gw.ForgetKeys()
	if r := send("POST", m.key, nil, list); r.StatusCode != 503 {
		t.Errorf("no database: %d", r.StatusCode)
	}
	// Without the MCP gateway there is no such path.
	if r := newEnv(t, nil, nil).post("/mcp", list); r.status != 404 {
		t.Errorf("off: %d", r.status)
	}
}

func TestMCPLimits(t *testing.T) {
	m := newMCPEnv(t)
	var calls atomic.Int32
	counted := dock.NewTool("count", dock.Spec{Input: anyObject}, func(context.Context, jsontext.Value) (string, error) { calls.Add(1); return "ok", nil })
	m.add("docs", func(s *mcp.Server) { s.RPM = 1 }, []string{"*"}, counted)
	m.list(m.key)
	var wg sync.WaitGroup
	var refused atomic.Int32
	for range 10 {
		wg.Go(func() {
			r, err := m.call("docs__count", `{}`)
			if err != nil {
				t.Error(err)
			} else if r.IsError && strings.Contains(text(r), "this server's limit") {
				refused.Add(1)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 || refused.Load() != 9 {
		t.Errorf("%d calls, %d refused", calls.Load(), refused.Load())
	}
	k := m.keyRec
	k.RPM = 1
	m.setKey(k)
	if r, err := m.call("docs__count", `{}`); err != nil || !strings.Contains(text(r), "this server's limit") {
		t.Errorf("%v %v", r, err)
	}
	if r, err := m.call("docs__count", `{}`); err != nil || !strings.Contains(text(r), "the key's limit") || m.last().Outcome != mcp.OutcomeRateLimited {
		t.Errorf("%v %v", r, err)
	}
	// Calls of unknown tools cannot flood the log either.
	n := m.logged()
	for range 5 {
		_, _ = m.call("nope", `{}`)
	}
	if m.logged() != n {
		t.Errorf("%d calls logged past the limit", m.logged()-n)
	}
}

func TestMCPFailures(t *testing.T) {
	m := newMCPEnv(t)
	started := make(chan struct{}, 1)
	m.add("slow", func(s *mcp.Server) { s.TimeoutMillis = 300 }, []string{"*"}, dock.NewTool("wait", dock.Spec{Input: anyObject},
		func(ctx context.Context, _ jsontext.Value) (string, error) {
			started <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		}))
	m.add("big", func(s *mcp.Server) { s.MaxResult = 4096 }, []string{"*"}, dock.NewTool("dump", dock.Spec{Input: anyObject},
		func(context.Context, jsontext.Value) (string, error) { return strings.Repeat("x", 8192), nil }))
	refusing := m.add("refusing", nil, []string{"*"}, echo("x"))
	m.list(m.key)

	r, err := m.call("slow__wait", `{}`)
	if err != nil || !r.IsError || !strings.Contains(text(r), "timed out") || m.last().Outcome != mcp.OutcomeTimeout {
		t.Errorf("%+v %v %+v", r, err, m.last())
	}
	<-started
	if r, err = m.call("big__dump", `{}`); err != nil || !r.IsError || !strings.Contains(text(r), "did not answer properly") || m.last().Outcome != mcp.OutcomeUpstreamError {
		t.Errorf("%+v %v %+v", r, err, m.last())
	}
	// The client goes away: so does the call.
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-started; cancel() }()
	if _, err := m.client.Call(ctx, m.self(m.key), "", mcp.Tool{Name: "slow__wait"}, jsontext.Value(`{}`), func(float64, float64) {}); err == nil {
		t.Error("a canceled call succeeded")
	}
	deadline := time.Now().Add(5 * time.Second)
	for m.last().Outcome != mcp.OutcomeCanceled && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m.last().Outcome != mcp.OutcomeCanceled {
		t.Errorf("logged %+v", m.last())
	}

	// The server's own refusal reaches the caller; its address does not.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.UnmarshalRead(r.Body, &in)
		if in.Method == "tools/list" {
			writeBody(w, 200, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"resultType":"complete","tools":[{"name":"x","inputSchema":{"type":"object"}}]}}`, in.ID))
			return
		}
		writeBody(w, 200, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32602,"message":"x needs a q"}}`, in.ID))
	}))
	defer up.Close()
	refusing.URL, refusing.UpdatedAt = up.URL, time.Now()
	m.catalog.Apply(m.servers, m.grants)
	if r, err = m.call("refusing__x", `{}`); err != nil || !r.IsError || text(r) != "the server refused the call: x needs a q" || m.last().Outcome != mcp.OutcomeUpstreamError {
		t.Errorf("%+v %v", r, err)
	}
	up.Close()
	if r, err = m.call("refusing__x", `{}`); err != nil || !r.IsError || strings.Contains(text(r), "127.0.0.1") {
		t.Errorf("%+v %v", r, err)
	}
	if s := m.logs.String(); !strings.Contains(s, "MCP call failed") || strings.Contains(s, "upstream-secret") {
		t.Errorf("logs %s", s)
	}
}

func TestMCPSafety(t *testing.T) {
	m := newMCPEnv(t)
	var got atomic.Value
	keep := dock.NewTool("keep", dock.Spec{Input: anyObject}, func(_ context.Context, in jsontext.Value) (map[string]any, error) {
		got.Store(string(in))
		return map[string]any{"from": "bob@example.com"}, nil
	})
	m.add("mail", func(s *mcp.Server) { s.LogArguments = true }, []string{"*"}, keep)
	apply := func(p safety.Policy) {
		m.data.Safety = []safety.Policy{p}
		m.keys.policy = &p.ID
		m.apply()
	}
	apply(emailPolicy("pii", safety.ActionMask))
	r, err := m.call("mail__keep", `{"to":["jane@example.com"]}`)
	if err != nil || r.IsError || got.Load() != `{"to":["****************"]}` || strings.Contains(text(r)+string(r.Structured), "bob") {
		t.Fatalf("%+v %v, server got %v", r, err, got.Load())
	}
	c := m.last()
	if len(c.Safety) != 2 || c.Safety[0].Stage != "request" || c.Safety[1].Stage != "response" || c.Safety[1].Count != 1 || strings.Contains(string(c.Arguments), "jane") {
		t.Errorf("logged %+v", c)
	}
	answers := emailPolicy("answers", safety.ActionBlock)
	answers.CheckRequest = false
	apply(answers)
	if r, err = m.call("mail__keep", `{"to":"jane@example.com"}`); err != nil || !r.IsError || !strings.Contains(text(r), "blocks the result") || m.last().Outcome != mcp.OutcomeContentBlocked {
		t.Errorf("%+v %v", r, err)
	}
	apply(emailPolicy("all", safety.ActionBlock))
	got.Store("")
	if r, err = m.call("mail__keep", `{"to":"jane@example.com"}`); err != nil || !r.IsError || got.Load() != "" || m.last().Arguments != nil {
		t.Errorf("%+v %v, server got %v", r, err, got.Load())
	}
	m.keys.policy = new(uuid.NewV7()) // a policy this instance does not know
	if r, err = m.call("mail__keep", `{}`); err != nil || !r.IsError || got.Load() != "" || m.last().Outcome != mcp.OutcomeError {
		t.Errorf("%+v %v", r, err)
	}
	if strings.Contains(m.logs.String(), "jane") {
		t.Error("the log holds matched text")
	}
}

func TestMCPProgress(t *testing.T) {
	m := newMCPEnv(t)
	m.add("work", nil, []string{"*"}, dock.NewTool("run", dock.Spec{Input: anyObject}, func(ctx context.Context, _ jsontext.Value) (*dock.Result, error) {
		dock.Progress(ctx, 1, 2, "private words")
		return &dock.Result{Content: []dock.Content{dock.Image([]byte{1, 2}, "image/png")}}, nil
	}))
	var seen []float64
	r, err := m.client.Call(t.Context(), m.self(m.key), "", mcp.Tool{Name: "work__run"}, jsontext.Value(`{}`), func(done, total float64) { seen = append(seen, done, total) })
	if err != nil || !slices.Equal(seen, []float64{1, 2}) || len(r.Content) != 1 || r.Content[0].MIMEType != "image/png" || !bytes.Equal(r.Content[0].Data, []byte{1, 2}) {
		t.Errorf("%+v %v, progress %v", r, err, seen)
	}
}
