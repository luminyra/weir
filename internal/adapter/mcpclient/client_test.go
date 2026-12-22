package mcpclient

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dock"
	transclient "github.com/luminyra/trans/client"

	"github.com/luminyra/weir/internal/domain/mcp"
)

func client(t *testing.T) *Client {
	t.Helper()
	c, err := New(Config{Version: "1", AllowPrivateNetworks: true})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func serve(t *testing.T, h http.HandlerFunc) mcp.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return mcp.Server{ID: uuid.NewV7(), Name: "s", URL: srv.URL + "/mcp", Token: "secret", Headers: map[string]string{"X-Team": "a"}, UpdatedAt: time.Now()}
}

func schema(s string) dock.Schema { return dock.MustParseSchema(s) }

// tools is a server of dock's, an implementation of its own.
func tools(t *testing.T, o dock.Options) *dock.Server {
	t.Helper()
	o.Identity, o.PageSize = dock.Static(dock.Principal{Subject: "weir"}), 2
	s, err := dock.NewServer(o)
	if err != nil {
		t.Fatal(err)
	}
	object := schema(`{"type":"object","properties":{"text":{"type":"string"}}}`)
	if err := s.Add(
		dock.NewTool("echo", dock.Spec{Title: "Echo", Description: "Says it again.", Input: object, Output: object,
			Annotations: dock.Annotations{ReadOnly: dock.Yes, Destructive: dock.No}}, func(_ context.Context, in map[string]any) (map[string]any, error) { return in, nil }),
		dock.NewTool("fail", dock.Spec{Input: dock.Object()}, func(context.Context, struct{}) (string, error) { return "", dock.Fail("no luck") }),
		dock.NewTool("picture", dock.Spec{Input: dock.Object()}, func(context.Context, struct{}) (*dock.Result, error) {
			return &dock.Result{Content: []dock.Content{dock.Image([]byte{1, 2}, "image/png")}}, nil
		}),
		dock.NewTool("slow", dock.Spec{Input: dock.Object()}, func(ctx context.Context, _ struct{}) (string, error) {
			dock.Progress(ctx, 1, 2, "half")
			dock.Progress(ctx, 2, 2, "")
			return "done", nil
		}),
	); err != nil {
		t.Fatal(err)
	}
	return s
}

// memory is dock's session store.
type memory struct{ m sync.Map }

func (s *memory) Create(_ context.Context, v dock.Session) error { s.m.Store(v.ID, v); return nil }
func (s *memory) Get(_ context.Context, id string) (dock.Session, bool, error) {
	v, ok := s.m.Load(id)
	if !ok {
		return dock.Session{}, false, nil
	}
	return v.(dock.Session), true, nil
}
func (s *memory) Delete(_ context.Context, id string) error { s.m.Delete(id); return nil }

func TestBothEras(t *testing.T) {
	modern := tools(t, dock.Options{})
	sessions := &memory{}
	old := tools(t, dock.Options{Sessions: sessions})
	stateless := tools(t, dock.Options{})
	var probes, inits atomic.Int32
	// An earlier server: it knows nothing of the current revision.
	earlier := func(h http.Handler, refuse func(http.ResponseWriter)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Mcp-Protocol-Version") == versionModern {
				probes.Add(1)
				refuse(w)
				return
			}
			if r.Header.Get("Mcp-Method") != "" {
				t.Error("a header of the current revision")
			}
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"initialize"`) {
				inits.Add(1)
			}
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			h.ServeHTTP(w, r)
		}
	}
	for name, tc := range map[string]struct {
		h       http.HandlerFunc
		version string
		inits   int32
	}{
		"modern":    {modern.ServeHTTP, versionModern, 0},
		"sessions":  {earlier(old, func(w http.ResponseWriter) { http.Error(w, "Bad Request: no session", 400) }), versionLegacy, 2},
		"stateless": {earlier(stateless, func(w http.ResponseWriter) { w.WriteHeader(404) }), versionLegacy, 2},
		"error in a 200": {earlier(stateless, func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"not initialized"}}`)
		}), versionLegacy, 2},
		"unsupported": {earlier(stateless, func(w http.ResponseWriter) {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"Unsupported","data":{"supported":["2025-06-18"]}}}`)
		}), versionLegacy, 2},
	} {
		t.Run(name, func(t *testing.T) {
			probes.Store(0)
			inits.Store(0)
			s := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-Team") != "a" {
					t.Errorf("%s %v", r.Method, r.Header)
				}
				tc.h(w, r)
			})
			c := client(t)
			l, err := c.Tools(t.Context(), s)
			if err != nil || len(l.Tools) != 4 || l.Version != tc.version || len(l.Skipped) != 0 {
				t.Fatalf("%+v %v", l, err)
			}
			byName := map[string]mcp.Tool{}
			for _, tool := range l.Tools {
				byName[tool.Name] = tool
			}
			echo := byName["echo"]
			if echo.Title != "Echo" || echo.Output["type"] != "object" || !*echo.Annotations.ReadOnly || *echo.Annotations.Destructive || echo.Annotations.OpenWorld != nil {
				t.Errorf("%+v", echo)
			}
			res, err := c.Call(t.Context(), s, "app", echo, jsontext.Value(`{"text":"hé"}`), nil)
			if err != nil || res.IsError || string(res.Structured) != `{"text":"hé"}` || len(res.Content) != 1 || res.Bytes == 0 {
				t.Errorf("%+v %v", res, err)
			}
			if res, err := c.Call(t.Context(), s, "app", byName["fail"], jsontext.Value(`{}`), nil); err != nil || !res.IsError || res.Content[0].Text != "no luck" {
				t.Errorf("%+v %v", res, err)
			}
			if res, err := c.Call(t.Context(), s, "app", byName["picture"], jsontext.Value(`{}`), nil); err != nil || string(res.Content[0].Data) != "\x01\x02" || res.Content[0].MIMEType != "image/png" {
				t.Errorf("%+v %v", res, err)
			}
			var steps []float64
			if res, err := c.Call(t.Context(), s, "app", byName["slow"], jsontext.Value(`{}`), func(done, total float64) { steps = append(steps, done, total) }); err != nil || res.Content[0].Text != "done" || !reflect.DeepEqual(steps, []float64{1, 2, 2, 2}) {
				t.Errorf("%+v %v %v", res, err, steps)
			}
			_, err = c.Call(t.Context(), s, "app", mcp.Tool{Name: "nope"}, jsontext.Value(`{}`), nil)
			if e, ok := errors.AsType[*Error](err); !ok || e.Code != -32602 {
				t.Errorf("unknown tool: %v", err)
			}
			// The era was found out once, and each scope has a session.
			if want := min(tc.inits, 1); probes.Load() != want || inits.Load() != tc.inits {
				t.Errorf("%d probes, %d handshakes", probes.Load(), inits.Load())
			}
		})
	}
}

// A session the server ended is opened again, once, and the call sent
// again, since a 404 means that it did not run.
func TestSessionExpires(t *testing.T) {
	sessions := &memory{}
	old := tools(t, dock.Options{Sessions: sessions})
	s := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Protocol-Version") == versionModern {
			w.WriteHeader(400)
			return
		}
		old.ServeHTTP(w, r)
	})
	c := client(t)
	if _, err := c.Tools(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	sessions.m.Clear()
	if _, err := c.Tools(t.Context(), s); err != nil {
		t.Errorf("after the session ended: %v", err)
	}
	// Concurrent calls of one scope share one handshake.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := c.Call(t.Context(), s, "x", mcp.Tool{Name: "fail"}, jsontext.Value(`{}`), nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	n := 0
	sessions.m.Range(func(any, any) bool { n++; return true })
	if n != 2 {
		t.Errorf("%d sessions, want the listing's and the scope's", n)
	}
	c.Forget(func(uuid.UUID) bool { return false })
	if len(c.eras)+len(c.sessions) != 0 {
		t.Error("not forgotten")
	}
}

type rpc struct {
	ID     jsontext.Value `json:"id"`
	Method string         `json:"method"`
	Params jsontext.Value `json:"params"`
}

// fake answers each request with a result or a whole body.
func fake(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, m rpc) string) mcp.Server {
	t.Helper()
	return serve(t, func(w http.ResponseWriter, r *http.Request) {
		var m rpc
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &m); err != nil {
			t.Error(err)
		}
		if w.Header().Set("Content-Type", "application/json"); r.Header.Get("Accept") != "application/json, text/event-stream" {
			t.Error("Accept")
		}
		if out := answer(w, r, m); strings.HasPrefix(out, "{") {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, out)
		} else {
			_, _ = io.WriteString(w, strings.ReplaceAll(out, "$ID", string(m.ID)))
		}
	})
}

// Arguments the schema marks go into headers, encoded; when the schema
// changes the server's HeaderMismatch has it read again.
func TestParameterHeaders(t *testing.T) {
	header := "Region"
	var calls int
	s := fake(t, func(w http.ResponseWriter, r *http.Request, m rpc) string {
		if m.Method == "tools/list" {
			return `{"resultType":"complete","tools":[{"name":"q","inputSchema":{"type":"object","properties":{
				"region":{"type":"string","x-mcp-header":"` + header + `"},"deep":{"type":"object","properties":{"n":{"type":"integer","x-mcp-header":"N"},"b":{"type":["boolean","null"],"x-mcp-header":"B"}}},
				"x-mcp-header":{"type":"string"}}}},
				{"name":"bad","inputSchema":{"type":"object","properties":{"n":{"type":"number","x-mcp-header":"N"}}}},
				{"name":"dup","inputSchema":{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"N"},"b":{"type":"string","x-mcp-header":"n"}}}},
				{"name":"items","inputSchema":{"type":"object","properties":{"a":{"type":"array","items":{"type":"string","x-mcp-header":"N"}}}}},
				{"name":"empty","inputSchema":{"type":"object","properties":{"a":{"type":"string","x-mcp-header":""}}}},
				{"name":"no object","inputSchema":{"type":"object"}},{"name":"list","inputSchema":{"type":"array"}},{"name":"q"}]}`
		}
		calls++
		if r.Header.Get("Mcp-Name") != "q" || r.Header.Get("Mcp-Method") != "tools/call" {
			t.Errorf("%v", r.Header)
		}
		if r.Header.Get("Mcp-Param-"+header) != "=?base64?5YyX5Lqs?=" || r.Header.Get("Mcp-Param-N") != "42" || r.Header.Values("Mcp-Param-B") != nil {
			w.WriteHeader(400)
			return ` {"jsonrpc":"2.0","id":$ID,"error":{"code":-32020,"message":"Header mismatch"}}`
		}
		return `{"resultType":"complete","content":[{"type":"resource_link","uri":"file:///a"}],"structuredContent":[1]}`
	})
	c := client(t)
	l, err := c.Tools(t.Context(), s)
	if err != nil || len(l.Tools) != 1 || len(l.Skipped) != 7 {
		t.Fatalf("%+v %v", l, err)
	}
	if text, _ := json.Marshal(l.Tools[0].Input); strings.Count(string(text), annotation) != 1 {
		t.Errorf("the annotations are still in the schema: %s", text)
	}
	args := jsontext.Value(`{"region":"北京","deep":{"n":42,"b":null}}`)
	res, err := c.Call(t.Context(), s, "", l.Tools[0], args, nil)
	if err != nil || calls != 1 || res.Structured != nil || res.Content[0].Text != `{"type":"resource_link","uri":"file:///a"}` {
		t.Fatalf("%+v %v, %d calls", res, err, calls)
	}
	header = "Place"
	if _, err := c.Call(t.Context(), s, "", l.Tools[0], args, nil); err != nil || calls != 3 {
		t.Errorf("after the schema changed: %v, %d calls", err, calls)
	}
}

func TestEncodeHeader(t *testing.T) {
	for in, want := range map[string]string{"us-west1": "us-west1", "a b": "a b", "Hello, 世界": "=?base64?SGVsbG8sIOS4lueVjA==?=", " padded ": "=?base64?IHBhZGRlZCA=?=",
		"line1\nline2": "=?base64?bGluZTEKbGluZTI=?=", "=?base64?literal?=": "=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?="} {
		if got := encodeHeader(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

// Answers that are no result of the call are errors, and a call that may
// have run is not sent again.
func TestCallFails(t *testing.T) {
	var calls atomic.Int32
	reply := ""
	status := 200
	kind := "application/json"
	s := fake(t, func(w http.ResponseWriter, _ *http.Request, m rpc) string {
		if m.Method != "tools/call" {
			if m.Method != "initialize" {
				t.Errorf("%s", m.Method)
			}
			w.WriteHeader(400)
			return ""
		}
		calls.Add(1)
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Location", "http://169.254.169.254/")
		w.WriteHeader(status)
		return reply
	})
	for name, tc := range map[string]struct {
		status int
		kind   string
		reply  string
		want   string
	}{
		"redirect":      {302, "", "", "follows no redirects"},
		"credential":    {401, "text/plain", "x", "refuses the credential"},
		"failure":       {503, "text/plain", "x", "answered 503"},
		"error":         {200, "application/json", ` {"jsonrpc":"2.0","id":$ID,"error":{"code":-32603,"message":"boom"}}`, "boom"},
		"error, 500":    {500, "application/json", ` {"jsonrpc":"2.0","id":$ID,"error":{"code":-32603,"message":"boom"}}`, "boom"},
		"other request": {200, "application/json", ` {"jsonrpc":"2.0","id":"x","result":{}}`, "another request"},
		"no JSON":       {200, "application/json", "x", "no JSON-RPC"},
		"no result":     {200, "application/json", ` {"jsonrpc":"2.0","id":$ID}`, "no result"},
		"input":         {200, "application/json", `{"resultType":"input_required"}`, "asks for input"},
		"content":       {200, "application/json", `{"content":[{"type":"image","data":"%"}]}`, "not valid"},
		"too large":     {200, "application/json", strings.Repeat(" ", 2000), "larger than"},
		"cut stream":    {200, "text/event-stream", ": ping\r\n\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"x\"}\r\n\r\n", "ended without"},
		"large stream":  {200, "text/event-stream", strings.Repeat(": ping\n", 300), "larger than"},
		"bad event":     {200, "text/event-stream", "data: x\n\n", "no JSON-RPC"},
	} {
		calls.Store(0)
		status, kind, reply = tc.status, tc.kind, tc.reply
		s.MaxResult = 1000
		_, err := client(t).Call(t.Context(), s, "", mcp.Tool{Name: "a"}, jsontext.Value(`{}`), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) || calls.Load() != 1 || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v, %d calls", name, err, calls.Load())
		}
	}
	// A stream whose data comes in several lines, after other events.
	status, kind = 200, "text/event-stream"
	reply = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"ping\"}\n\ndata: {\"jsonrpc\":\"2.0\",\ndata: \"id\":$ID,\"result\":{\"content\":[]}}\n\n"
	if res, err := client(t).Call(t.Context(), s, "", mcp.Tool{Name: "a"}, jsontext.Value(`{}`), nil); err != nil || res.IsError {
		t.Errorf("%+v %v", res, err)
	}
}

// A server of revision 2025-11-25 opens a stream with an event that has an
// ID and no data, so that the client can resume it.
func TestPrimingEvent(t *testing.T) {
	s := fake(t, func(w http.ResponseWriter, _ *http.Request, _ rpc) string {
		w.Header().Set("Content-Type", "text/event-stream")
		return "id: 1\nretry: 100\ndata:\n\nid: 2\ndata: {\"jsonrpc\":\"2.0\",\"id\":$ID,\"result\":{\"content\":[]}}\n\n"
	})
	if _, err := client(t).Call(t.Context(), s, "", mcp.Tool{Name: "a"}, jsontext.Value(`{}`), nil); err != nil {
		t.Error(err)
	}
}

// A server of the current revision alone may refuse a call with a status
// that a server of an earlier one answers to everything. Its words are the
// answer, not those of the handshake it does not know.
func TestRefusedWithStatus(t *testing.T) {
	s := fake(t, func(w http.ResponseWriter, _ *http.Request, m rpc) string {
		if m.Method == "initialize" {
			w.WriteHeader(404)
			return ` {"jsonrpc":"2.0","id":$ID,"error":{"code":-32601,"message":"Method not found"}}`
		}
		w.WriteHeader(400)
		return ` {"jsonrpc":"2.0","id":$ID,"error":{"code":-32602,"message":"no such page"}}`
	})
	_, err := client(t).Call(t.Context(), s, "", mcp.Tool{Name: "a"}, jsontext.Value(`{}`), nil)
	if e, ok := errors.AsType[*Error](err); !ok || e.Refusal() != "no such page" {
		t.Errorf("%v", err)
	}
}

// A server that is neither is reported, and asked again the next time.
func TestNoProtocol(t *testing.T) {
	var version string
	s := fake(t, func(w http.ResponseWriter, _ *http.Request, m rpc) string {
		if m.Method == "initialize" && version != "" {
			return `{"protocolVersion":"` + version + `"}`
		}
		w.WriteHeader(404)
		return "not found"
	})
	c := client(t)
	if _, err := c.Tools(t.Context(), s); err == nil || !strings.Contains(err.Error(), "initialize: the server answered 404") {
		t.Errorf("%v", err)
	}
	version = "2024-11-05"
	if _, err := c.Tools(t.Context(), s); err == nil || !strings.Contains(err.Error(), "protocol version weir does not") {
		t.Errorf("%v", err)
	}
	version = "2025-06-18"
	if _, err := c.Tools(t.Context(), s); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("no initialized: %v", err)
	}
	pages := fake(t, func(_ http.ResponseWriter, _ *http.Request, m rpc) string {
		return `{"tools":[],"nextCursor":` + string(m.ID) + `0}`
	})
	if _, err := client(t).Tools(t.Context(), pages); err == nil {
		t.Error("cursor that is no string")
	}
	pages = fake(t, func(_ http.ResponseWriter, _ *http.Request, m rpc) string {
		return `{"tools":[],"nextCursor":"` + string(m.ID) + `"}`
	})
	if _, err := client(t).Tools(t.Context(), pages); err == nil || !strings.Contains(err.Error(), "does not end") {
		t.Errorf("%v", err)
	}
}

// A call given up is cancelled at a server of an earlier revision.
func TestCancel(t *testing.T) {
	got := make(chan string, 1)
	started := make(chan struct{})
	s := fake(t, func(w http.ResponseWriter, r *http.Request, m rpc) string {
		switch {
		case r.Header.Get("Mcp-Protocol-Version") == versionModern:
			w.WriteHeader(400)
		case m.Method == "initialize":
			w.Header().Set("Mcp-Session-Id", "s1")
			return `{"protocolVersion":"2025-11-25"}`
		case m.Method == "notifications/cancelled":
			got <- r.Header.Get("Mcp-Session-Id") + string(m.Params)
			w.WriteHeader(202)
		case m.Method == "tools/call":
			close(started)
			<-r.Context().Done()
		default:
			w.WriteHeader(202)
		}
		return ""
	})
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-started; cancel() }()
	if _, err := client(t).Call(ctx, s, "a", mcp.Tool{Name: "a"}, jsontext.Value(`{}`), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	select {
	case v := <-got:
		if !strings.HasPrefix(v, `s1{`) || !strings.Contains(v, `"requestId":3`) {
			t.Error(v)
		}
	case <-time.After(5 * time.Second):
		t.Error("not cancelled")
	}
}

// Without permission, a server on a private or loopback address is not
// reached, by its address or by a name that leads there.
func TestGuard(t *testing.T) {
	reached := false
	s := serve(t, func(http.ResponseWriter, *http.Request) { reached = true })
	t.Setenv("HTTP_PROXY", s.URL) // and no proxy is asked to
	c, err := New(Config{Wrap: func(rt http.RoundTripper) http.RoundTripper { return rt }})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{s.URL, strings.Replace(s.URL, "127.0.0.1", "localhost", 1), "http://169.254.169.254/latest", "http://10.0.0.1:1/", "http://[::1]:1/"} {
		s.URL = u
		if _, err := c.Tools(t.Context(), s); !errors.Is(err, transclient.ErrBlocked) {
			t.Errorf("%s: %v", u, err)
		}
	}
	if reached {
		t.Error("reached")
	}
}
