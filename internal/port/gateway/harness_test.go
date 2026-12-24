package gateway

import (
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// fake is a scripted upstream.
type fake struct {
	t      *testing.T
	srv    *httptest.Server
	calls  atomic.Int32
	mu     sync.Mutex
	last   *http.Request
	body   []byte
	handle func(w http.ResponseWriter, r *http.Request, body []byte)
}

func newFake(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, body []byte)) *fake {
	f := &fake{t: t, handle: handle}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.last, f.body = r.Clone(context.Background()), body
		h := f.handle
		f.mu.Unlock()
		h(w, r, body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) setHandler(h func(w http.ResponseWriter, r *http.Request, body []byte)) {
	f.mu.Lock()
	f.handle = h
	f.mu.Unlock()
}

func (f *fake) request() (*http.Request, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var m map[string]any
	_ = json.Unmarshal(f.body, &m)
	return f.last, m
}

func writeBody(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func writeSSE(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, e := range events {
		_, _ = io.WriteString(w, e+"\n\n")
		w.(http.Flusher).Flush()
	}
}

func isStream(body []byte) bool {
	var v struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &v)
	return v.Stream
}

// openAIUpstream answers Chat Completions requests.
func openAIUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.URL.Path != "/v1/chat/completions" {
		writeBody(w, 404, `{"error":{"message":"not found","type":"invalid_request_error"}}`)
		return
	}
	if !isStream(body) {
		writeBody(w, 200, `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"hello from openai"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
		return
	}
	writeSSE(w,
		`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{"role":"assistant","content":"hello "},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{"content":"stream"},"finish_reason":"stop"}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		`data: [DONE]`)
}

// anthropicUpstream answers Messages requests.
func anthropicUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	switch r.URL.Path {
	case "/v1/messages":
	case "/v1/messages/count_tokens":
		writeBody(w, 200, `{"input_tokens":42}`)
		return
	default:
		writeBody(w, 404, `{"type":"error","error":{"type":"not_found_error","message":"not found"}}`)
		return
	}
	if !isStream(body) {
		writeBody(w, 200, `{"id":"msg_1","type":"message","role":"assistant","model":"up-model","content":[{"type":"text","text":"hello from anthropic"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":5}}`)
		return
	}
	writeSSE(w,
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"up-model\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":10,\"output_tokens\":1}}}",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hello stream\"}}",
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":5}}",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}")
}

// geminiUpstream answers generateContent requests.
func geminiUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	if strings.HasSuffix(r.URL.Path, ":countTokens") {
		writeBody(w, 200, `{"totalTokens":17}`)
		return
	}
	if !strings.Contains(r.URL.Path, ":generateContent") && !strings.Contains(r.URL.Path, ":streamGenerateContent") {
		writeBody(w, 404, `{"error":{"code":404,"message":"not found","status":"NOT_FOUND"}}`)
		return
	}
	const reply = `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello from gemini"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15},"modelVersion":"up-model"}`
	if strings.Contains(r.URL.Path, ":streamGenerateContent") {
		writeSSE(w, "data: "+reply)
		return
	}
	writeBody(w, 200, reply)
}

type keyStore struct {
	limits map[string][]budget.Limit
	policy *uuid.UUID // the application's content policy
	app    uuid.UUID
	// durable stores the application's usage before its answers end.
	durable bool
	state   func() *inference.State
	mu      sync.Mutex
	keys    map[string]access.Key
	err     error
}

func (s *keyStore) Key(_ context.Context, id string) (access.Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return access.Key{}, s.err
	}
	k, ok := s.keys[id]
	if !ok {
		return access.Key{}, domain.ErrNotFound
	}
	return k, nil
}

func (s *keyStore) Access(ctx context.Context, id string) (Principal, error) {
	k, err := s.Key(ctx, id)
	if err != nil {
		return Principal{}, err
	}
	m, ok := s.state().Member(k.MemberID)
	if !ok {
		return Principal{}, domain.ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return Principal{Key: &k, Member: m, Limits: s.limits, Application: app.Application{ID: s.app, Allowed: []string{"*"}, SafetyPolicy: s.policy, DurableUsage: s.durable}}, nil
}

type recorder struct {
	mu   sync.Mutex
	recs []usage.Record
}

func (r *recorder) Record(u usage.Record) {
	r.mu.Lock()
	r.recs = append(r.recs, u)
	r.mu.Unlock()
}

func (r *recorder) last(t *testing.T) usage.Record {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.recs) == 0 {
		t.Fatal("no usage recorded")
	}
	return r.recs[len(r.recs)-1]
}

type disabled struct {
	mu    sync.Mutex
	ids   []uuid.UUID
	creds []uuid.UUID
	why   []string
	ch    chan struct{}
}

func (d *disabled) DisableCredential(_ context.Context, _, id uuid.UUID, reason string) (bool, error) {
	d.mu.Lock()
	d.creds, d.why = append(d.creds, id), append(d.why, reason)
	d.mu.Unlock()
	d.ch <- struct{}{}
	return true, nil
}

func (d *disabled) DisableProvider(_ context.Context, id uuid.UUID, reason string) (bool, error) {
	d.mu.Lock()
	d.ids, d.why = append(d.ids, id), append(d.why, reason)
	d.mu.Unlock()
	d.ch <- struct{}{}
	return true, nil
}

// env is a gateway with members, keys and fake upstreams.
type env struct {
	t      *testing.T
	gw     *Gateway
	keys   *keyStore
	rec    *recorder
	dis    *disabled
	data   inference.Data
	member access.Member
	key    string // the member's key
	keyRec access.Key
	admin  string
	clock  *clock
	srv    *httptest.Server
	prices *pricing.Prices
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newProvider(name, preset string, endpoints map[string]string) upstream.Provider {
	return upstream.Provider{ID: uuid.NewV7(), Name: name, Preset: preset, Endpoints: endpoints, Credential: "sk-" + name}
}

func newRoute(name string, strategy routing.Strategy, targets ...routing.Target) routing.Route {
	return routing.Route{ID: uuid.NewV7(), Name: name, Strategy: strategy, Targets: targets}
}

// testWire reaches the fake upstreams, as weir reaches providers.
var testWire = provider.NewWire()

// build makes a snapshot of d whose providers use the default client.
func build(d inference.Data) *inference.State {
	return inference.Build(d, testWire, func(string) (*http.Client, error) { return http.DefaultClient, nil })
}

// newEnv builds a gateway serving providers and routes.
func newEnv(t *testing.T, providers []upstream.Provider, routes []routing.Route, configure ...func(*Options)) *env {
	t.Helper()
	return newRoutedEnv(t, providers, routes, nil, configure...)
}

// newRoutedEnv is newEnv whose router route configures.
func newRoutedEnv(t *testing.T, providers []upstream.Provider, routes []routing.Route, route func(*inference.RouterOptions), configure ...func(*Options)) *env {
	t.Helper()
	e := &env{t: t, keys: &keyStore{keys: map[string]access.Key{}}, rec: &recorder{},
		dis: &disabled{ch: make(chan struct{}, 10)}, clock: &clock{t: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}}
	e.member = access.Member{ID: uuid.NewV7(), Name: "alice", Role: access.RoleMember}
	adminMember := access.Member{ID: uuid.NewV7(), Name: "root", Role: access.RoleAdmin}
	e.key, e.keyRec = e.newKey(e.member.ID, false)
	e.admin, _ = e.newKey(adminMember.ID, true)
	e.prices = pricing.New()
	e.prices.SetModels([]routing.Model{{Name: "up-model", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
		toll.InputTokens: 3 * toll.DollarPerMillion, toll.OutputTokens: 15 * toll.DollarPerMillion,
	}}}})
	e.data = inference.Data{Members: []access.Member{e.member, adminMember}, Providers: providers, Routes: routes}
	o := Options{Keys: e.keys, Wire: testWire, Recorder: e.rec, Disabler: e.dis, Version: "test",
		now: e.clock.now, rnd: func(int) int { return 0 }, Logger: slog.New(slog.DiscardHandler)}
	for _, f := range configure {
		f(&o)
	}
	ro := inference.RouterOptions{Prices: e.prices, Quota: quota.Reader{}, Logger: o.Logger, Now: o.now, Tracer: tracerOf(o.TracerProvider)}
	if route != nil {
		route(&ro)
	}
	r, err := inference.NewRouter(build(e.data), ro)
	if err != nil {
		t.Fatal(err)
	}
	gw, err := New(r, o)
	if err != nil {
		t.Fatal(err)
	}
	e.gw = gw
	e.keys.state = gw.State
	e.srv = httptest.NewServer(gw)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) newKey(member uuid.UUID, admin bool) (string, access.Key) {
	raw, rec, err := seal.GenerateAPIKey(KeyPrefix)
	if err != nil {
		e.t.Fatal(err)
	}
	k := access.Key{ID: rec.ID, Hash: rec.Hash, MemberID: member, Admin: admin}
	e.keys.mu.Lock()
	e.keys.keys[k.ID] = k
	e.keys.mu.Unlock()
	return raw, k
}

// setKey replaces a key record and forgets the cached copy.
func (e *env) setKey(k access.Key) {
	e.keys.mu.Lock()
	e.keys.keys[k.ID] = k
	e.keys.mu.Unlock()
	e.gw.ForgetKey(k.ID)
}

// apply serves data again.
func (e *env) apply() {
	e.gw.Apply(build(e.data))
}

type response struct {
	status int
	header http.Header
	body   string
	json   map[string]any
}

func (e *env) do(method, path, body string, header map[string]string) response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	r := response{status: resp.StatusCode, header: resp.Header, body: string(data)}
	_ = json.Unmarshal(data, &r.json)
	return r
}

func (e *env) post(path, body string) response {
	e.t.Helper()
	return e.do(http.MethodPost, path, body, map[string]string{"Authorization": "Bearer " + e.key})
}

// dig walks a decoded JSON value by keys and indexes.
func dig(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[k]
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				return nil
			}
			v = a[k]
		}
	}
	return v
}

const (
	chatBody      = `{"model":"%s","messages":[{"role":"user","content":"hi"}]}`
	chatStream    = `{"model":"%s","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`
	messagesBody  = `{"model":"%s","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`
	messagesSSE   = `{"model":"%s","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	responsesBody = `{"model":"%s","input":"hi"}`
	geminiBody    = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
)

func (e *env) setBudget(b spend.Budget) {
	e.keys.mu.Lock()
	defer e.keys.mu.Unlock()
	e.keys.limits = map[string][]budget.Limit{b.Subject: b.BudgetLimits()}
}
