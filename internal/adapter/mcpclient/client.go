// Package mcpclient calls Model Context Protocol servers over Streamable
// HTTP. It speaks revision 2026-07-28, whose requests stand alone, and
// falls back to the revisions before it, which open with an initialize
// handshake and may keep a session. It lists and calls tools and offers a
// server nothing in return: no sampling, elicitation or roots.
package mcpclient

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	transclient "github.com/luminyra/trans/client"

	"github.com/luminyra/weir/internal/domain/mcp"
)

// The protocol revisions weir speaks: the current one, and the earlier
// ones that share its transport.
const (
	versionModern = "2026-07-28"
	versionLegacy = "2025-11-25"
)

var legacyVersions = []string{versionLegacy, "2025-06-18", "2025-03-26"}

// The JSON-RPC errors that only servers of the current revision send.
const (
	codeHeaderMismatch     = -32020
	codeMissingCapability  = -32021
	codeUnsupportedVersion = -32022
	codeMethodNotFound     = -32601
)

const (
	maxPages     = 50
	maxTools     = 1000
	maxErrorBody = 64 << 10
	// sessionIdle is how long an unused session is kept.
	sessionIdle   = 30 * time.Minute
	cancelTimeout = 5 * time.Second
)

// Config configures a [Client].
type Config struct {
	// Version is weir's, told to servers.
	Version string
	// MaxResultBytes bounds an answer of a server that sets no limit.
	MaxResultBytes int64
	// AllowPrivateNetworks lets servers resolve to private, loopback and
	// link-local addresses, which are refused by default against
	// server-side request forgery.
	AllowPrivateNetworks bool
	// Wrap, when set, wraps the transport, such as to trace it.
	Wrap func(http.RoundTripper) http.RoundTripper
}

// Client calls MCP servers. It is safe for concurrent use.
type Client struct {
	cfg    Config
	hc     *http.Client
	lastID atomic.Int64

	mu       sync.Mutex
	eras     map[uuid.UUID]era
	sessions map[sessionKey]*session
}

// era remembers that a server, as it was configured at a time, speaks the
// current revision or an earlier one.
type era struct {
	at     time.Time
	modern bool
}

// sessionKey tells sessions apart: a server may keep state in a session,
// so each scope, an application, has its own.
type sessionKey struct {
	server uuid.UUID
	scope  string
}

type session struct {
	mu      sync.Mutex // held while it opens
	at      time.Time  // the server's configuration
	used    time.Time
	open    bool
	id      string
	version string
}

// New returns a client.
func New(cfg Config) (*Client, error) {
	base := http.DefaultTransport.(*http.Transport).Clone()
	// The environment's proxy would connect in weir's place, past the
	// guard below.
	base.Proxy = nil
	base.MaxIdleConnsPerHost = 32
	c := &Client{cfg: cfg, eras: map[uuid.UUID]era{}, sessions: map[sessionKey]*session{}}
	if cfg.AllowPrivateNetworks {
		c.hc = &http.Client{Transport: base, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	} else {
		guard, err := transclient.NewGuard(transclient.GuardConfig{MaxRedirects: -1})
		if err != nil {
			return nil, err
		}
		c.hc = guard.Client(base)
	}
	if cfg.Wrap != nil {
		c.hc.Transport = cfg.Wrap(c.hc.Transport)
	}
	return c, nil
}

// Error is a JSON-RPC error a server answered with.
type Error struct {
	Status  int
	Code    int64
	Message string
	data    jsontext.Value
}

func (e *Error) Error() string { return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message) }

// Refusal is the server's own words, for whoever called the tool.
func (e *Error) Refusal() string { return e.Message }

// statusError is an answer that is no JSON-RPC message.
type statusError int

func (e statusError) Error() string {
	switch {
	case e == http.StatusUnauthorized || e == http.StatusForbidden:
		return fmt.Sprintf("the server answered %d: it refuses the credential", int(e))
	case e >= 300 && e < 400:
		return fmt.Sprintf("the server answered %d: weir follows no redirects; set the final URL", int(e))
	}
	return fmt.Sprintf("the server answered %d", int(e))
}

var (
	errTooLarge = errors.New("the answer is larger than the limit")
	errInput    = errors.New("the server asks for input weir cannot give, such as sampling or elicitation")
)

// Tools lists the tools of a server.
func (c *Client) Tools(ctx context.Context, s mcp.Server) (mcp.Listing, error) {
	var out mcp.Listing
	seen := map[string]bool{}
	cursor := ""
	for range maxPages {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		a, err := c.request(ctx, &s, call{method: "tools/list", params: params})
		if err != nil {
			return mcp.Listing{}, err
		}
		out.Version = a.version
		var page struct {
			Tools      []wireTool `json:"tools"`
			NextCursor string     `json:"nextCursor"`
		}
		if err := json.Unmarshal(a.result, &page); err != nil {
			return mcp.Listing{}, errors.New("the server's list of tools is not valid")
		}
		for _, w := range page.Tools {
			t, reason := w.tool(a.version == versionModern)
			switch {
			case reason == "" && len(s.Name)+len(mcp.Separator)+len(t.Name) > 128:
				reason = "the name is too long with the server's name before it"
			case reason == "" && seen[t.Name]:
				reason = "another tool has the same name"
			case reason == "" && len(out.Tools) == maxTools:
				reason = "weir takes at most 1000 tools of a server"
			}
			if reason != "" {
				out.Skipped = append(out.Skipped, mcp.Skipped{Name: w.Name, Reason: reason})
				continue
			}
			seen[t.Name] = true
			out.Tools = append(out.Tools, t)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			return out, nil
		}
		cursor = page.NextCursor
	}
	return mcp.Listing{}, errors.New("the server's list of tools does not end")
}

// Call calls a tool of a server. Calls of one scope may share a session
// with a server that keeps them. progress, unless nil, is told how far the
// call has come. A call is sent again only when the server certainly did
// not run it.
func (c *Client) Call(ctx context.Context, s mcp.Server, scope string, t mcp.Tool, args jsontext.Value, progress func(done, total float64)) (mcp.Result, error) {
	in := call{method: "tools/call", name: t.Name, scope: scope, progress: progress, tool: t,
		params: map[string]any{"name": t.Name, "arguments": args}}
	a, err := c.request(ctx, &s, in)
	if e, ok := errors.AsType[*Error](err); ok && e.Code == codeHeaderMismatch {
		// The tool's schema changed: read it again for the arguments that
		// go into headers.
		if l, lerr := c.Tools(ctx, s); lerr == nil {
			if i := slices.IndexFunc(l.Tools, func(n mcp.Tool) bool { return n.Name == t.Name }); i >= 0 {
				in.tool = l.Tools[i]
				a, err = c.request(ctx, &s, in)
			}
		}
	}
	if err != nil {
		return mcp.Result{}, err
	}
	return result(a)
}

type call struct {
	method   string
	params   map[string]any
	name     string
	tool     mcp.Tool
	scope    string
	progress func(done, total float64)
}

type answer struct {
	result  jsontext.Value
	version string
	bytes   int64
}

// request makes one request in the revision the server speaks, finding it
// out on the first.
func (c *Client) request(ctx context.Context, s *mcp.Server, in call) (answer, error) {
	c.mu.Lock()
	e, known := c.eras[s.ID]
	c.mu.Unlock()
	known = known && e.at.Equal(s.UpdatedAt)
	var refusal *Error
	if !known || e.modern {
		a, err := c.modern(ctx, s, in)
		if !legacy(err, in.method) {
			if err == nil || modernError(err) {
				c.remember(s, true)
			}
			return a, err
		}
		refusal, _ = errors.AsType[*Error](err)
	}
	a, err := c.legacy(ctx, s, in)
	if err == nil {
		c.remember(s, false)
	} else if _, ok := errors.AsType[*handshakeError](err); ok {
		c.forget(s) // find out again: the server may have been replaced
		if refusal != nil && ctx.Err() == nil {
			// It speaks no earlier revision, so its error was the answer.
			return a, refusal
		}
	}
	return a, err
}

func (c *Client) remember(s *mcp.Server, modern bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.eras[s.ID] = era{at: s.UpdatedAt, modern: modern}
}

func (c *Client) forget(s *mcp.Server) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.eras, s.ID)
}

// Forget drops what the client remembers of the servers keep does not
// report.
func (c *Client) Forget(keep func(uuid.UUID) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.eras {
		if !keep(id) {
			delete(c.eras, id)
		}
	}
	for k := range c.sessions {
		if !keep(k.server) {
			delete(c.sessions, k)
		}
	}
}

// modernError reports an error only a server of the current revision
// sends.
func modernError(err error) bool {
	e, ok := errors.AsType[*Error](err)
	return ok && (e.Code == codeHeaderMismatch || e.Code == codeMissingCapability || e.Code == codeUnsupportedVersion ||
		(e.Code == codeMethodNotFound && e.Status == http.StatusNotFound))
}

// legacy reports whether the error of a request in the current revision
// tells that the server speaks an earlier one: a 4xx without an error of
// the current revision, or its list of supported versions. Some servers
// answer a request before initialize with a JSON-RPC error in a 200; that
// is taken as one for a listing only, since a tool may have run.
func legacy(err error, method string) bool {
	if err == nil {
		return false
	}
	if e, ok := errors.AsType[*Error](err); ok {
		switch {
		case e.Code == codeUnsupportedVersion:
			var data struct {
				Supported []string `json:"supported"`
			}
			_ = json.Unmarshal(e.data, &data)
			return slices.ContainsFunc(data.Supported, func(v string) bool { return slices.Contains(legacyVersions, v) })
		case modernError(err):
			return false
		case e.Status == http.StatusOK:
			return method == "tools/list"
		}
		return refused(e.Status)
	}
	status, ok := errors.AsType[statusError](err)
	return ok && refused(int(status))
}

func refused(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusTooManyRequests
}

func (c *Client) modern(ctx context.Context, s *mcp.Server, in call) (answer, error) {
	h := http.Header{}
	h.Set("Mcp-Protocol-Version", versionModern)
	h.Set("Mcp-Method", in.method)
	if in.name != "" {
		h.Set("Mcp-Name", encodeHeader(in.name))
		args, _ := in.params["arguments"].(jsontext.Value)
		paramHeaders(h, in.tool.Params, args)
	}
	meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    versionModern,
		"io.modelcontextprotocol/clientInfo":         c.info(),
		"io.modelcontextprotocol/clientCapabilities": struct{}{},
	}
	a, _, err := c.send(ctx, s, in, h, meta)
	a.version = versionModern
	return a, err
}

func (c *Client) info() map[string]string {
	return map[string]string{"name": "weir", "version": cmp.Or(c.cfg.Version, "dev")}
}

// handshakeError is a failed initialize.
type handshakeError struct{ err error }

func (e *handshakeError) Error() string { return "initialize: " + e.err.Error() }
func (e *handshakeError) Unwrap() error { return e.err }

func (c *Client) legacy(ctx context.Context, s *mcp.Server, in call) (answer, error) {
	for again := false; ; again = true {
		sess := c.session(s, in.scope)
		id, version, err := c.open(ctx, s, sess)
		if err != nil {
			return answer{}, &handshakeError{err}
		}
		h := http.Header{}
		legacyHeaders(h, id, version)
		a, reqID, err := c.send(ctx, s, in, h, map[string]any{})
		a.version = version
		status := 0
		if e, ok := errors.AsType[statusError](err); ok {
			status = int(e)
		} else if e, ok := errors.AsType[*Error](err); ok {
			status = e.Status
		}
		switch {
		case status == http.StatusNotFound && id != "" && !again:
			// The server ended the session: open another.
			c.drop(s, in.scope, sess)
			continue
		case err != nil && ctx.Err() != nil:
			// A closed connection does not cancel a request here.
			go c.cancelled(context.WithoutCancel(ctx), s, h, reqID)
		}
		return a, err
	}
}

func legacyHeaders(h http.Header, id, version string) {
	if version != "" && version != "2025-03-26" { // which has no such header
		h.Set("Mcp-Protocol-Version", version)
	}
	if id != "" {
		h.Set("Mcp-Session-Id", id)
	}
}

func (c *Client) cancelled(ctx context.Context, s *mcp.Server, h http.Header, id int64) {
	ctx, cancel := context.WithTimeout(ctx, cancelTimeout)
	defer cancel()
	_ = c.notify(ctx, s, h, "notifications/cancelled", map[string]any{"requestId": id, "reason": "the caller went away or the time ran out"})
}

func (c *Client) session(s *mcp.Server, scope string) *session {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	key := sessionKey{s.ID, scope}
	sess := c.sessions[key]
	if sess == nil || !sess.at.Equal(s.UpdatedAt) {
		for k, old := range c.sessions {
			if now.Sub(old.used) > sessionIdle {
				delete(c.sessions, k)
			}
		}
		sess = &session{at: s.UpdatedAt}
		c.sessions[key] = sess
	}
	sess.used = now
	return sess
}

func (c *Client) drop(s *mcp.Server, scope string, sess *session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if key := (sessionKey{s.ID, scope}); c.sessions[key] == sess {
		delete(c.sessions, key)
	}
}

// open does the initialize handshake of a session, once.
func (c *Client) open(ctx context.Context, s *mcp.Server, sess *session) (id, version string, err error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.open {
		return sess.id, sess.version, nil
	}
	reqID := c.lastID.Add(1)
	resp, err := c.post(ctx, s, http.Header{}, message{ID: number(reqID), Method: "initialize", Params: raw(map[string]any{
		"protocolVersion": versionLegacy, "capabilities": struct{}{}, "clientInfo": c.info(),
	})})
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	a, err := c.read(resp, s, reqID, nil)
	if err != nil {
		return "", "", err
	}
	var res struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(a.result, &res) != nil || !slices.Contains(legacyVersions, res.ProtocolVersion) {
		return "", "", fmt.Errorf("the server speaks a protocol version weir does not: %.40q", res.ProtocolVersion)
	}
	id = resp.Header.Get("Mcp-Session-Id")
	h := http.Header{}
	legacyHeaders(h, id, res.ProtocolVersion)
	if err := c.notify(ctx, s, h, "notifications/initialized", nil); err != nil {
		return "", "", err
	}
	sess.id, sess.version, sess.open = id, res.ProtocolVersion, true
	return sess.id, sess.version, nil
}

// message is a JSON-RPC message.
type message struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id,omitzero"`
	Method  string         `json:"method,omitzero"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  jsontext.Value `json:"result,omitzero"`
	Error   *struct {
		Code    int64          `json:"code"`
		Message string         `json:"message"`
		Data    jsontext.Value `json:"data"`
	} `json:"error,omitzero"`
}

func number(n int64) jsontext.Value { return strconv.AppendInt(nil, n, 10) }

func raw(v any) jsontext.Value {
	b, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil
	}
	return b
}

// send makes one request and returns its result, and its ID.
func (c *Client) send(ctx context.Context, s *mcp.Server, in call, h http.Header, meta map[string]any) (answer, int64, error) {
	id := c.lastID.Add(1)
	if in.progress != nil {
		meta["progressToken"] = id
	}
	params := map[string]any{}
	maps.Copy(params, in.params)
	if len(meta) > 0 {
		params["_meta"] = meta
	}
	resp, err := c.post(ctx, s, h, message{ID: number(id), Method: in.method, Params: raw(params)})
	if err != nil {
		return answer{}, id, err
	}
	defer func() { _ = resp.Body.Close() }()
	a, err := c.read(resp, s, id, in.progress)
	return a, id, err
}

func (c *Client) notify(ctx context.Context, s *mcp.Server, h http.Header, method string, params map[string]any) error {
	m := message{Method: method}
	if params != nil {
		m.Params = raw(params)
	}
	resp, err := c.post(ctx, s, h, m)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.CopyN(io.Discard, resp.Body, maxErrorBody)
	if resp.StatusCode >= 300 {
		return statusError(resp.StatusCode)
	}
	return nil
}

// post sends a message with the server's credentials.
func (c *Client) post(ctx context.Context, s *mcp.Server, h http.Header, m message) (*http.Response, error) {
	m.JSONRPC = "2.0"
	body, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the server's URL is not valid")
	}
	for k, v := range s.Headers {
		req.Header.Set(k, v)
	}
	if s.Token != "" {
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	maps.Copy(req.Header, h)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "weir/"+cmp.Or(c.cfg.Version, "dev"))
	resp, err := c.hc.Do(req)
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err // without the URL, which may hold a secret
	}
	return resp, err
}

// read reads the response to the request with an ID, from a JSON body or
// an event stream.
func (c *Client) read(resp *http.Response, s *mcp.Server, id int64, progress func(done, total float64)) (answer, error) {
	limit := cmp.Or(s.MaxResult, c.cfg.MaxResultBytes, int64(8<<20))
	if resp.StatusCode >= 300 {
		limit = maxErrorBody
	}
	body := &counter{r: resp.Body, limit: limit}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode < 300 && kind == "text/event-stream" {
		m, err := readEvents(body, id, progress)
		if err != nil {
			return answer{bytes: body.n}, err
		}
		a, err := m.answer(resp.StatusCode)
		a.bytes = body.n
		return a, err
	}
	data, err := io.ReadAll(body)
	if err != nil && resp.StatusCode < 300 {
		return answer{bytes: body.n}, err
	}
	var m message
	err = json.Unmarshal(data, &m)
	switch {
	case resp.StatusCode >= 300 && (err != nil || m.Error == nil):
		return answer{bytes: body.n}, statusError(resp.StatusCode)
	case err != nil:
		return answer{bytes: body.n}, errors.New("the answer is no JSON-RPC message")
	case resp.StatusCode < 300 && !m.answers(id):
		return answer{bytes: body.n}, errors.New("the answer is to another request")
	}
	a, err := m.answer(resp.StatusCode)
	a.bytes = body.n
	return a, err
}

func (m *message) answers(id int64) bool {
	return m.Method == "" && (string(m.ID) == strconv.FormatInt(id, 10) || (m.Error != nil && (len(m.ID) == 0 || m.ID.Kind() == 'n')))
}

func (m *message) answer(status int) (answer, error) {
	if m.Error != nil {
		return answer{}, &Error{Status: status, Code: m.Error.Code, Message: clip(m.Error.Message, 2000), data: m.Error.Data}
	}
	if m.Result.Kind() != '{' {
		return answer{}, errors.New("the answer has no result")
	}
	return answer{result: m.Result}, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// counter counts the bytes read and refuses more than limit.
type counter struct {
	r        io.Reader
	n, limit int64
}

func (c *counter) Read(p []byte) (int, error) {
	if c.n > c.limit {
		return 0, errTooLarge
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		return n, errTooLarge
	}
	return n, err
}
