//go:build integration

package admin_test

import (
	"context"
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
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/gateway"
)

type harness struct {
	t      *testing.T
	st     *persistence.Store
	gw     *gateway.Gateway
	srv    *httptest.Server
	admin  string // admin key
	root   access.Member
	prices *pricing.Prices
	alerts *fakeAlerts
	cat    *catalog.Catalog
}

type fakeAlerts struct {
	mu     sync.Mutex
	events []alert.Event
	tested []alert.Endpoint
	fail   error
}

func (f *fakeAlerts) Emit(_ context.Context, e alert.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
	return f.fail
}

func (f *fakeAlerts) SendTest(_ context.Context, ep alert.Endpoint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tested = append(f.tested, ep)
	return f.fail
}

func (f *fakeAlerts) types() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		out = append(out, e.Type)
	}
	return out
}

func clients(string) (*http.Client, error) { return http.DefaultClient, nil }

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := t.Context()
	db, st := dbtest.Store(t)
	h := &harness{t: t, st: st, prices: pricing.New(), alerts: &fakeAlerts{}}
	h.root = access.Member{Name: "root", Role: access.RoleAdmin}
	if err := st.CreateMember(ctx, &h.root); err != nil {
		t.Fatal(err)
	}
	raw, rec, _ := seal.GenerateAPIKey(gateway.KeyPrefix)
	if err := st.CreateKey(ctx, &access.Key{ID: rec.ID, Hash: rec.Hash, MemberID: h.root.ID, Admin: true}); err != nil {
		t.Fatal(err)
	}
	h.admin = raw
	bs, _ := budget.NewPostgresStore(db.Pool())
	tracker, err := budget.New(bs, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracker.Close() })
	logger := slog.New(slog.DiscardHandler)
	wire := provider.NewWire()
	router, err := inference.NewRouter(inference.Build(h.data(ctx), wire, clients), inference.RouterOptions{Prices: h.prices, Quota: quota.Reader{}, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	h.gw, err = gateway.New(router, gateway.Options{Keys: st, Wire: wire, Budget: tracker, Logger: logger, KeyCacheTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	reload := func(ctx context.Context) error {
		h.gw.Apply(inference.Build(h.data(ctx), wire, clients))
		return nil
	}
	h.cat = &catalog.Catalog{}
	docs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api.json" {
			_, _ = io.WriteString(w, `{"openai":{"models":{"gpt-cat":{"name":"GPT Cat","limit":{"context":400000,"output":128000}}}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"gpt-cat":{"input_cost_per_token":0.000002,"output_cost_per_token":0.000008,"litellm_provider":"openai","mode":"chat"}}`)
	}))
	t.Cleanup(docs.Close)
	syncer := catalog.NewSyncer(catalog.Config{ModelsDevURL: docs.URL + "/api.json", LiteLLMURL: docs.URL + "/prices.json", Interval: time.Hour}, st)
	syncCatalog := syncFunc(func(ctx context.Context) ([]catalog.Report, error) {
		reports, err := syncer.Sync(ctx, true)
		if src, _ := st.CatalogSource(ctx, catalog.ModelsDev); src.Data != nil {
			info, _ := catalog.DecodeInfo(src.Data)
			h.cat.Set(info)
		}
		if src, _ := st.CatalogSource(ctx, catalog.LiteLLM); src.Data != nil {
			entries, _ := catalog.DecodeEntries(src.Data)
			_ = h.prices.SetSynced(entries)
		}
		return reports, err
	})
	services := compose.NewServices(compose.Deps{Store: st, Wards: trustedWard{},
		Reload: reload, Logger: logger, Tracker: tracker, Notifier: h.alerts, Prices: h.prices, Catalog: h.cat, Syncer: syncCatalog})
	services.Bind(h.gw, router.NewQuotaPoller(inference.QuotaOptions{}))
	api := admin.New(admin.Options{Services: services.Admin(), Auth: h.gw})
	mux := http.NewServeMux()
	mux.Handle(admin.Prefix, api)
	mux.Handle("/", h.gw)
	h.srv = httptest.NewServer(mux)
	t.Cleanup(h.srv.Close)
	return h
}

// syncFunc syncs the catalogs with a function.
type syncFunc func(context.Context) ([]catalog.Report, error)

func (f syncFunc) Sync(ctx context.Context, _ bool) ([]catalog.Report, error) { return f(ctx) }

func (h *harness) data(ctx context.Context) inference.Data {
	var d inference.Data
	d.Members, _ = h.st.Members(ctx)
	d.Projects, _ = h.st.Projects(ctx)
	d.Providers, _ = h.st.Providers(ctx)
	d.Routes, _ = h.st.Routes(ctx)
	d.Models, _ = h.st.Models(ctx)

	h.prices.SetModels(d.Models)
	return d
}

type reply struct {
	status int
	body   string
	v      map[string]any
}

func (h *harness) call(key, method, path, body string) reply {
	h.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, r)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	out := reply{status: resp.StatusCode, body: string(data)}
	_ = json.Unmarshal(data, &out.v)
	return out
}

func (h *harness) must(status int, r reply) reply {
	h.t.Helper()
	if r.status != status {
		h.t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
	return r
}

func str(v any, path ...string) string {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}
	s, _ := v.(string)
	return s
}

func list(v map[string]any, name string) []any {
	l, _ := v[name].([]any)
	return l
}

func TestAccess(t *testing.T) {
	h := newHarness(t)
	h.must(401, h.call("", "GET", "/weir/v1/admin/members", ""))
	h.must(401, h.call("weir_bad_key", "GET", "/weir/v1/me", ""))
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/status", ""))
	r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/presets", ""))
	if len(list(r.v, "presets")) < 5 {
		t.Errorf("presets: %s", r.body)
	}

	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"alice","email":"alice@example.com"}`))
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"alice","name":"laptop"}`))
	key := str(r.v, "key")
	if !strings.HasPrefix(key, "weir_") {
		t.Fatalf("created key %q", key)
	}
	// A member key reads its own records but not the admin API.
	h.must(403, h.call(key, "GET", "/weir/v1/admin/members", ""))
	r = h.must(200, h.call(key, "GET", "/weir/v1/me", ""))
	if str(r.v, "member", "name") != "alice" {
		t.Errorf("me: %s", r.body)
	}
	r = h.must(200, h.call(key, "GET", "/weir/v1/me/keys", ""))
	if len(list(r.v, "keys")) != 1 {
		t.Errorf("my keys: %s", r.body)
	}
	// Only an admin member's key can be an admin key.
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"alice","admin":true}`))
	// Revoking a key ends it at once on this instance.
	id := str(r.v["keys"].([]any)[0], "id")
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"revoked":true}`))
	h.must(401, h.call(key, "GET", "/weir/v1/me", ""))
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"revoked":false,"rpm":5,"allowed":["claude-*"],"expires_at":"2099-01-01T00:00:00Z","name":"renamed"}`))
	r = h.must(200, h.call(key, "GET", "/weir/v1/me", ""))
	if str(r.v, "key", "name") != "renamed" {
		t.Errorf("updated key: %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"expires_at":"tomorrow"}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/keys/"+id, ""))
	h.must(401, h.call(key, "GET", "/weir/v1/me", ""))

	// An admin cannot lock themselves out.
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/me", ""))
	self := str(r.v, "key", "id")
	h.must(400, h.call(h.admin, "DELETE", "/weir/v1/admin/keys/"+self, ""))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+self, `{"revoked":true}`))
	h.must(400, h.call(h.admin, "DELETE", "/weir/v1/admin/members/root", ""))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/members/root", `{"role":"member"}`))
}

func TestBodies(t *testing.T) {
	h := newHarness(t)
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"x","nope":1}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":""}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"x","role":"king"}`))
	req, _ := http.NewRequest("POST", h.srv.URL+"/weir/v1/admin/members", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Authorization", "Bearer "+h.admin)
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("text/plain: %d", resp.StatusCode)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"`+strings.Repeat("x", 2<<20)+`"}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"bob"}`))
	h.must(409, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"BOB"}`))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/members/nobody", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/members/"+uuid.NewV7().String(), ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/usage?from=yesterday", ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/usage?to=soon", ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=planet", ""))

	// Lists come in pages.
	var names []string
	path := "/weir/v1/admin/members?limit=1"
	for range 5 {
		r := h.must(200, h.call(h.admin, "GET", path, ""))
		for _, m := range list(r.v, "members") {
			names = append(names, str(m, "name"))
		}
		next := str(r.v, "next")
		if next == "" {
			break
		}
		path = "/weir/v1/admin/members?limit=1&after=" + next
	}
	if len(names) < 2 || !slices.IsSorted(names) {
		t.Errorf("paged members %v", names)
	}
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/members?after=bogus", ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=-1", ""))
	for _, res := range []string{"projects", "keys", "providers", "routes", "models", "budgets", "usage/recent", "audit"} {
		h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/"+res+"?limit=2", ""))
	}
}

func TestMembersAndProjects(t *testing.T) {
	h := newHarness(t)
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"carol","role":"member"}`))
	id := str(r.v, "id")
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/members/carol", `{"email":"c@example.com","id":"`+uuid.NewV7().String()+`"}`))
	if str(r.v, "id") != id || str(r.v, "email") != "c@example.com" {
		t.Errorf("patched member: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/members/"+id, ""))
	if str(r.v, "name") != "carol" {
		t.Errorf("get by id: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/members", ""))
	if len(list(r.v, "members")) != 2 {
		t.Errorf("members: %s", r.body)
	}
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/members/carol", ""))
	h.must(404, h.call(h.admin, "DELETE", "/weir/v1/admin/members/carol", ""))

	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/projects", `{"name":"web","description":"site"}`))
	pid := str(r.v, "id")
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/projects/web", `{"description":"the site"}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/projects/"+pid, ""))
	if str(r.v, "description") != "the site" {
		t.Errorf("project: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/projects", ""))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"root","project":"web"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"root","project":"nope"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"nobody"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/keys?member=root", ""))
	if len(list(r.v, "keys")) != 2 {
		t.Errorf("root's keys: %s", r.body)
	}
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/keys?member=nobody", ""))
	kid := str(list(r.v, "keys")[0], "id")
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/keys/"+kid, ""))
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+kid, `{"project":""}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+kid, `{"project":"nope"}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/projects/web", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/projects/web", ""))
}

// upstream is an OpenAI-compatible fake.
func fakeUpstream(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	}))
	t.Cleanup(s.Close)
	return s
}

func TestProvidersRoutesAndTraffic(t *testing.T) {
	h := newHarness(t)
	up := fakeUpstream(t)
	body := fmt.Sprintf(`{"name":"compat","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-test","headers":{"X-Team":"a"}}`, up.URL+"/v1")
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", body))
	if strings.Contains(r.body, "sk-test") || r.v["has_credential"] != true {
		t.Errorf("provider view leaks or lacks the credential flag: %s", r.body)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"x","preset":"no-such-preset"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"x/y","preset":"openai"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"x","preset":"openai","headers":{"Authorization":"Bearer z"}}`))

	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/providers/compat/test", `{"model":"m"}`))
	res := list(r.v, "results")
	if len(res) != 1 || res[0].(map[string]any)["ok"] != true {
		t.Errorf("provider test: %s", r.body)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers/compat/test", `{}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers/compat/test", `{"model":"m","dialect":"gemini"}`))

	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"chat","targets":[{"provider":"ghost","model":"m"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"chat","targets":[]}`))
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"chat","targets":[{"provider":"compat","model":"m"}]}`))
	if r.v["sticky"] != true || str(r.v, "strategy") != "priority" || str(r.v, "stickiness") != "auto" {
		t.Errorf("route defaults: %s", r.body)
	}
	for _, c := range [][2]string{{`{"sticky":false}`, "off"}, {`{"stickiness":"session"}`, "session"}, {`{"sticky":true}`, "auto"}} {
		body, want := c[0], c[1]
		if r := h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/chat", body)); str(r.v, "stickiness") != want || r.v["sticky"] != (want != "off") {
			t.Errorf("%s: %s", body, r.body)
		}
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/chat", `{"stickiness":"always"}`))
	if r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes/chat", "")); str(r.v, "stickiness") != "auto" {
		t.Errorf("stored stickiness: %s", r.body)
	}
	// The route serves at once.
	r = h.must(200, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"ping"}]}`))
	if !strings.Contains(r.body, "pong") {
		t.Errorf("traffic: %s", r.body)
	}
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/chat", `{"description":"main","targets":[{"provider":"compat","model":"m2"}]}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes/chat", ""))
	if len(r.v["targets"].([]any)) != 1 || str(r.v["targets"].([]any)[0], "model") != "m2" {
		t.Errorf("patched route: %s", r.body)
	}
	if st := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes/chat/status", "")); len(list(st.v, "status")) != 1 ||
		list(st.v, "status")[0].(map[string]any)["available"] != true || list(st.v, "status")[0].(map[string]any)["samples"] != nil {
		t.Errorf("route status: %s", st.body)
	}
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/routes/ghost/status", ""))
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/chat", `{"strategy":"fastest"}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/chat", `{"strategy":"random"}`))
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes", ""))
	if str(r.v, "kind") != "chat" {
		t.Errorf("route kind: %s", r.body)
	}
	// Embedding routes need an openai endpoint, rerank routes a rerank one.
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"img","kind":"image","targets":[{"provider":"compat","model":"e"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"rr","kind":"rerank","targets":[{"provider":"compat","model":"r"}]}`))
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"emb","kind":"embedding","targets":[{"provider":"compat","model":"e"}]}`))
	if str(r.v, "kind") != "embedding" {
		t.Errorf("embedding route: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes/emb", ""))
	if str(r.v, "kind") != "embedding" {
		t.Errorf("stored kind: %s", r.body)
	}
	h.must(404, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"emb","messages":[{"role":"user","content":"ping"}]}`))
	h.must(200, h.call(h.admin, "POST", "/v1/embeddings", `{"model":"emb","input":"ping"}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/emb", ""))
	// Speech and transcription routes take an openai endpoint too.
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"say","kind":"speech","targets":[{"provider":"compat","model":"tts-1"}]}`))
	if str(r.v, "kind") != "speech" {
		t.Errorf("speech route: %s", r.body)
	}
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"hear","kind":"transcription","targets":[{"provider":"compat","model":"whisper-1"}]}`))
	if r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes/hear", "")); str(r.v, "kind") != "transcription" {
		t.Errorf("stored transcription kind: %s", r.body)
	}
	h.must(404, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"say","messages":[{"role":"user","content":"ping"}]}`))
	h.must(200, h.call(h.admin, "POST", "/v1/audio/speech", `{"model":"say","input":"ping","voice":"alloy"}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/say", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/hear", ""))

	// A wrong credential fails the test, and an update fixes it.
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/compat", `{"credential":"sk-wrong"}`))
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/providers/compat/test", `{"model":"m"}`))
	if list(r.v, "results")[0].(map[string]any)["ok"] != false {
		t.Errorf("test with a wrong key: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/compat", `{"credential":"sk-test","headers":{},"disabled":false}`))
	if hs, ok := r.v["headers"].(map[string]any); ok && len(hs) != 0 {
		t.Errorf("headers not replaced: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/compat", ""))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers", ""))
	if len(list(r.v, "providers")) != 1 {
		t.Errorf("providers: %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/compat", `{"endpoints":{"klingon":"http://x"}}`))

	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/models/unpriced", ""))
	if ts := list(r.v, "targets"); len(ts) != 1 || str(ts[0], "model") != "m2" || str(ts[0], "route") != "chat" {
		t.Errorf("unpriced: %s", r.body)
	}
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/models/m2", `{"price":{"rates":{"input_tokens":"1"}}}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/models/unpriced", ""))
	if len(list(r.v, "targets")) != 0 {
		t.Errorf("unpriced after pricing: %s", r.body)
	}
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/models/m2", ""))
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/models/m", `{"price":{"rates":{"input_tokens":"3","output_tokens":"15"}},"context_window":1000}`))
	h.must(400, h.call(h.admin, "PUT", "/weir/v1/admin/models/m", `{"price":{"rates":{"input_tokens":"-3"}}}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/models", ""))
	if len(list(r.v, "models")) != 1 {
		t.Errorf("models: %s", r.body)
	}
	// PATCH keeps what it does not name.
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/models/m", `{"max_output_tokens":64000}`))
	if r.v["context_window"] != float64(1000) || r.v["max_output_tokens"] != float64(64000) || r.v["price"] == nil {
		t.Errorf("patched model: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/models/m", `{"price":{"rates":{"output_tokens":"10"}}}`))
	if strings.Contains(r.body, "input_tokens") || r.v["max_output_tokens"] != float64(64000) {
		t.Errorf("patched price is not replaced: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/models/fresh", `{"context_window":5000}`))
	if r.v["context_window"] != float64(5000) || r.v["price"] != nil {
		t.Errorf("patched new model: %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/models/fresh", `{"context_window":-1}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/models/fresh", `{"window":1}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/models/fresh", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/models/m", ""))
	h.must(404, h.call(h.admin, "DELETE", "/weir/v1/admin/models/m", ""))

	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/chat", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/providers/compat", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/providers/compat", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/routes/chat", ""))

	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=100", ""))
	if n := len(list(r.v, "entries")); n != 25 {
		t.Errorf("audit has %d entries", n)
	}
	if strings.Contains(r.body, "sk-test") || strings.Contains(r.body, "sk-wrong") {
		t.Error("the audit log holds a credential")
	}
}

func TestBudgetsAndUsage(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"dave"}`))
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"dave"}`))
	key := str(r.v, "key")
	kid := str(r.v, "record", "id")

	h.must(400, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/member:dave", `{"limits":[{"window":"fortnight","max":"10"}]}`))
	h.must(400, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/member:dave", `{"limits":[]}`))
	h.must(400, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/planet:mars", `{"limits":[{"window":"day","max":"1"}]}`))
	h.must(404, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/member:nobody", `{"limits":[{"window":"day","max":"1"}]}`))
	r = h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/member:dave", `{"limits":[{"window":"month","max":"200"},{"window":"5h","max":"20"}]}`))
	if str(r.v, "name") != "dave" || len(r.v["limits"].([]any)) != 2 || str(r.v["limits"].([]any)[0], "spent") != "0.00" {
		t.Errorf("put budget: %s", r.body)
	}
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/key:"+kid, `{"limits":[{"window":"day","max":"1"}]}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/budgets", ""))
	if len(list(r.v, "budgets")) != 2 {
		t.Errorf("budgets: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/budgets/member:dave", ""))
	r = h.must(200, h.call(key, "GET", "/weir/v1/me/budgets", ""))
	if len(list(r.v, "budgets")) != 2 {
		t.Errorf("my budgets: %s", r.body)
	}
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/budgets/key:"+kid, ""))
	h.must(404, h.call(h.admin, "DELETE", "/weir/v1/admin/budgets/key:"+kid, ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/budgets/dave", ""))

	dave, _ := h.st.MemberByName(ctx, "dave")
	now := time.Now().UTC()
	if err := h.st.InsertUsage(ctx, []persistence.Usage{
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &dave.ID, ApplicationID: &app.DefaultID, KeyID: kid, Route: "chat", Provider: "p", Credential: "k1", Session: "sess-1", UpstreamModel: "m", Status: 200, InputTokens: 5, Cost: 1000},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &h.root.ID, KeyID: "x", Route: "chat", UpstreamModel: "m", Status: 200, Cost: 500},
	}); err != nil {
		t.Fatal(err)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage", ""))
	rows := list(r.v, "rows")
	if len(rows) != 2 || str(rows[0], "name") != "dave" || r.v["total_requests"] != float64(2) {
		t.Errorf("usage by member: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=model&member=dave&from="+now.Format("2006-01-02"), ""))
	if rows := list(r.v, "rows"); len(rows) != 1 || str(rows[0], "group") != "m" {
		t.Errorf("dave by model: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=credential&member=dave", ""))
	if rows := list(r.v, "rows"); len(rows) != 1 || str(rows[0], "group") != "p/k1" {
		t.Errorf("dave by credential: %s", r.body)
	}
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/usage?member=nobody", ""))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=session", ""))
	if rows := list(r.v, "rows"); len(rows) != 2 || str(rows[0], "group") != "sess-1" {
		t.Errorf("by session: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=route&session=sess-1", ""))
	if r.v["total_requests"] != float64(1) {
		t.Errorf("one session: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?session=sess-1", ""))
	if reqs := list(r.v, "requests"); len(reqs) != 1 || str(reqs[0], "session") != "sess-1" {
		t.Errorf("recent of a session: %s", r.body)
	}
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/projects", `{"name":"p"}`))
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=project&project=p", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/usage?project=nope", ""))
	r = h.must(200, h.call(key, "GET", "/weir/v1/me/usage", ""))
	if rows := list(r.v, "rows"); len(rows) != 1 || r.v["total_cost"] != "0.000001" {
		t.Errorf("my usage: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?member=dave&limit=5", ""))
	if len(list(r.v, "requests")) != 1 {
		t.Errorf("recent: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?member=nobody", ""))
}

func TestAlertEndpoints(t *testing.T) {
	h := newHarness(t)
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"ops","url":"https://hooks.example.com/secret/path?token=t"}`))
	ep := r.v["endpoint"].(map[string]any)
	if !strings.HasPrefix(str(r.v, "secret"), "whsec_") || str(ep, "format") != "standard" || ep["has_secret"] != true ||
		str(ep, "url") != "https://hooks.example.com/…" || strings.Contains(r.body, "token=t") {
		t.Errorf("created: %s", r.body)
	}
	id := str(ep, "id")
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"feishu","url":"https://open.feishu.cn/hook/x","format":"feishu","secret":"bot","events":["budget.*"]}`))
	h.must(409, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"OPS","url":"https://a.example.com","format":"slack"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"x","url":"ftp://a","format":"slack"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"x","url":"https://a.example.com","format":"pager"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"x","url":"https://a.example.com","format":"slack","secret":"s"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"x","url":"https://a.example.com","secret":"plain"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"x","url":"https://a.example.com","events":[""]}`))

	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/alerts", ""))
	if eps := list(r.v, "endpoints"); len(eps) != 2 || strings.Contains(r.body, "whsec_") || strings.Contains(r.body, `"bot"`) {
		t.Errorf("list: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/alerts/ops", ""))
	if str(r.v, "id") != id {
		t.Errorf("by name: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/alerts/"+id, ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/alerts/nope", ""))

	// Switching to Slack drops the secret; back to standard makes a new one.
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/alerts/ops", `{"format":"slack","events":["provider.*"]}`))
	if r.v["endpoint"].(map[string]any)["has_secret"] != false || r.v["secret"] != nil {
		t.Errorf("to slack: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/alerts/ops", `{"format":"standard"}`))
	if !strings.HasPrefix(str(r.v, "secret"), "whsec_") {
		t.Errorf("to standard: %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/alerts/ops", `{"bogus":1}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/alerts/ops", `{"url":"nope"}`))

	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/alerts/ops/test", ""))
	if r.v["ok"] != true || len(h.alerts.tested) != 1 || h.alerts.tested[0].URL != "https://hooks.example.com/secret/path?token=t" {
		t.Errorf("test: %s", r.body)
	}
	h.alerts.fail = errors.New("endpoint answered 500")
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/alerts/ops/test", ""))
	if r.v["ok"] != false || str(r.v, "error") != "endpoint answered 500" {
		t.Errorf("failed test: %s", r.body)
	}
	h.alerts.fail = nil

	// Turning a provider off and on alerts.
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"p","preset":"openai","credential":"sk"}`))
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/p", `{"disabled":true,"disabled_by":"auto","no_probe":true}`))
	if str(r.v, "disabled_by") != upstream.DisabledAdmin || r.v["no_probe"] != true {
		t.Errorf("disabled by hand: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/p", `{"disabled":false}`))
	if r.v["disabled_by"] != nil {
		t.Errorf("enabled: %s", r.body)
	}
	if got := h.alerts.types(); !slices.Equal(got, []string{alert.ProviderDisabled, alert.ProviderRecovered}) {
		t.Errorf("provider alerts %v", got)
	}

	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/alerts/ops", ""))
	h.must(404, h.call(h.admin, "DELETE", "/weir/v1/admin/alerts/ops", ""))
}

func TestCatalog(t *testing.T) {
	h := newHarness(t)
	r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/catalog", ""))
	if len(list(r.v, "sources")) != 0 || r.v["models"] != float64(0) {
		t.Errorf("before a sync: %s", r.body)
	}
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/catalog/models/gpt-cat", ""))

	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/catalog/sync", ""))
	sources := list(r.v, "sources")
	if len(sources) != 2 || sources[0].(map[string]any)["first"] != true || sources[1].(map[string]any)["models"] != float64(1) {
		t.Errorf("sync: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/catalog", ""))
	if s := list(r.v, "sources"); len(s) != 2 || str(s[0], "source") != "litellm" || str(s[0], "synced_at") == "" || r.v["models"] != float64(1) {
		t.Errorf("status: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/catalog/models/openai%2Fgpt-cat", ""))
	if r.v["context_window"] != float64(400000) || r.v["max_output_tokens"] != float64(128000) || str(r.v, "info", "name") != "GPT Cat" || r.v["price"] == nil || r.v["override"] != nil {
		t.Errorf("model: %s", r.body)
	}
	// An admin's model wins.
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/models/gpt-cat", `{"context_window":1000,"max_output_tokens":500,"price":{"rates":{"input_tokens":"9"}}}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/catalog/models/gpt-cat", ""))
	if r.v["context_window"] != float64(1000) || r.v["max_output_tokens"] != float64(500) || r.v["override"] == nil || str(r.v, "price", "rates", "input_tokens") != "9" {
		t.Errorf("override: %s", r.body)
	}
	// A second sync changes nothing.
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/catalog/sync", ""))
	for _, s := range list(r.v, "sources") {
		if m := s.(map[string]any); m["first"] != nil || m["added"] != nil {
			t.Errorf("second sync: %s", r.body)
		}
	}
}

func TestCredentials(t *testing.T) {
	h := newHarness(t)
	up := fakeUpstream(t)
	body := fmt.Sprintf(`{"name":"pool","preset":"openai-compatible","endpoints":{"openai":%q},"credentials":[{"label":"wrong","secret":"sk-wrong"},{"label":"right","secret":"sk-test","weight":2}]}`, up.URL+"/v1")
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", body))
	if strings.Contains(r.body, "sk-") || r.v["has_credential"] != true || len(list(r.v, "credentials")) != 2 {
		t.Errorf("provider view: %s", r.body)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"x","preset":"openai","credential":"a","credentials":[{"label":"b","secret":"c"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"x","preset":"openai","credentials":[{"label":"b"}]}`))

	// The first enabled credential is tested unless one is named.
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/test", `{"model":"m"}`))
	if list(r.v, "results")[0].(map[string]any)["ok"] != false {
		t.Errorf("test with the first credential: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/test", `{"model":"m","credential":"right"}`))
	if list(r.v, "results")[0].(map[string]any)["ok"] != true {
		t.Errorf("test with a named credential: %s", r.body)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/test", `{"model":"m","credential":"ghost"}`))

	// A provider of several credentials changes them one by one.
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"credential":"sk-x"}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"credentials":[]}`))

	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/credentials", `{"secret":"sk-third"}`))
	if str(r.v, "label") != "key-3" || strings.Contains(r.body, "sk-third") {
		t.Errorf("new credential: %s", r.body)
	}
	h.must(409, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/credentials", `{"label":"RIGHT","secret":"sk-y"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/credentials", `{"label":"a|b","secret":"sk-y"}`))
	h.must(404, h.call(h.admin, "POST", "/weir/v1/admin/providers/ghost/credentials", `{"secret":"sk-y"}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/credentials", ""))
	if len(list(r.v, "credentials")) != 3 || strings.Contains(r.body, "sk-") {
		t.Errorf("credentials: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/wrong", `{"disabled":true}`))
	if r.v["disabled"] != true || str(r.v, "disabled_by") != upstream.DisabledAdmin {
		t.Errorf("disabled credential: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool/credentials/wrong", `{"disabled":false,"label":"fixed","secret":"sk-test","weight":5}`))
	if r.v["disabled"] == true || str(r.v, "label") != "fixed" || r.v["weight"] != float64(5) {
		t.Errorf("enabled credential: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/credentials/fixed", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/credentials/wrong", ""))
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/providers/pool/test", `{"model":"m"}`))
	if list(r.v, "results")[0].(map[string]any)["ok"] != true {
		t.Errorf("test with the new secret: %s", r.body)
	}
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/providers/pool/credentials/key-3", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/providers/pool/credentials/right", ""))
	h.must(404, h.call(h.admin, "DELETE", "/weir/v1/admin/providers/pool/credentials/right", ""))

	// One credential left: credential replaces its secret, and "" removes it.
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"credential":"sk-other"}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/pool/credentials", ""))
	if cs := list(r.v, "credentials"); len(cs) != 1 || str(cs[0], "label") != "fixed" {
		t.Errorf("after replacing the secret: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"credential":""}`))
	if r.v["has_credential"] != false {
		t.Errorf("after removing the secret: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/pool", `{"credential":"sk-test"}`))
	if cs := list(r.v, "credentials"); len(cs) != 1 || str(cs[0], "label") != upstream.DefaultCredential {
		t.Errorf("after adding a secret: %s", r.body)
	}

	h.alerts.mu.Lock()
	var types []string
	for _, e := range h.alerts.events {
		types = append(types, e.Type)
	}
	h.alerts.mu.Unlock()
	if !slices.Contains(types, alert.CredentialDisabled) || !slices.Contains(types, alert.CredentialRecovered) {
		t.Errorf("alerts %v", types)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=100", ""))
	if strings.Contains(r.body, "sk-") {
		t.Error("the audit log holds a secret")
	}
}

func TestQuotaEndpoints(t *testing.T) {
	h := newHarness(t)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"left":4,"five":{"used":9,"limit":10}}`)
	}))
	t.Cleanup(relay.Close)
	body := fmt.Sprintf(`{"name":"relay","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-test",
		"quota":{"kind":"json","url":%q,"balance":"left","windows":[{"name":"5h","used":"five.used","limit":"five.limit"}]}}`, relay.URL+"/v1", relay.URL+"/usage")
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", body))
	if str(r.v, "quota", "kind") != "json" {
		t.Errorf("provider quota: %s", r.body)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"x","preset":"openai","quota":{"kind":"magic"}}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"plain","preset":"openai","credential":"sk"}`))

	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/relay/quota", ""))
	if q := list(r.v, "quotas"); len(q) != 1 || str(q[0], "source") != "json" || q[0].(map[string]any)["read_at"] != nil {
		t.Errorf("unread quota: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/providers/relay/quota/refresh", ""))
	if q := list(r.v, "quotas"); len(q) != 1 || q[0].(map[string]any)["balance"] != 4.0 || str(q[0], "credential") != "default" {
		t.Errorf("read quota: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/quota", ""))
	if len(list(r.v, "quotas")) != 1 {
		t.Errorf("all quotas: %s", r.body)
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/providers/plain/quota/refresh", ""))
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/providers/ghost/quota", ""))
	h.must(404, h.call(h.admin, "POST", "/weir/v1/admin/providers/ghost/quota/refresh", ""))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/relay", `{"quota":{"kind":"json"}}`))
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/providers/relay", `{"quota":{"kind":"off"}}`))
	if str(r.v, "quota", "kind") != "off" || str(r.v, "quota", "url") != "" {
		t.Errorf("quota replaced: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/providers/relay/quota", ""))
	if len(list(r.v, "quotas")) != 0 {
		t.Errorf("quota off: %s", r.body)
	}
}

func TestNestedRoutes(t *testing.T) {
	h := newHarness(t)
	up := fakeUpstream(t)
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", fmt.Sprintf(`{"name":"compat","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-test"}`, up.URL+"/v1")))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"top","targets":[{"route":"pool"}]}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"pool","targets":[{"provider":"compat","model":"m"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"top","targets":[{"route":"top"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"top","targets":[{"route":"pool","provider":"compat","model":"m"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"emb","kind":"embedding","targets":[{"route":"pool"}]}`))
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"top","targets":[{"route":"pool","priority":5},{"provider":"compat","model":"m2"}]}`))
	if str(r.v["targets"].([]any)[0], "route") != "pool" {
		t.Errorf("nested route: %s", r.body)
	}
	// The outer route is logged with the provider and model that served.
	r = h.must(200, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"top","messages":[{"role":"user","content":"ping"}]}`))
	if !strings.Contains(r.body, "pong") {
		t.Errorf("traffic: %s", r.body)
	}
	st := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/routes/top/status", ""))
	if s := list(st.v, "status"); len(s) != 2 || fmt.Sprint(s[0].(map[string]any)["via"]) != "[pool]" {
		t.Errorf("status: %s", st.body)
	}
	// A cycle through another route is refused, as is a change that
	// breaks a route targeting this one.
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/pool", `{"targets":[{"route":"top"}]}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/pool", `{"name":"pool2"}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/pool", `{"kind":"embedding"}`))
	h.must(400, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/pool", ""))
	// Four levels below a route are too many.
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"l2","targets":[{"route":"top"}]}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"l3","targets":[{"route":"l2"}]}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"l4","targets":[{"route":"l3"}]}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/l3", ""))
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/top", `{"targets":[{"provider":"compat","model":"m"}]}`))
	h.must(400, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/top", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/pool", ""))
}

func TestApplicationScope(t *testing.T) {
	h := newHarness(t)
	const admin = "/weir/v1/admin/"
	op := func(status int, method, path, body string) reply {
		t.Helper()
		return h.must(status, h.call(h.admin, method, admin+path, body))
	}
	op(201, "POST", "providers", `{"name":"p","preset":"openai","credential":"fake"}`)
	for _, name := range []string{"fast", "long", "other"} {
		op(201, "POST", "routes", fmt.Sprintf(`{"name":%q,"targets":[{"provider":"p","model":"upstream"}]}`, name))
	}
	item := op(201, "POST", "apps", `{"name":"editor","allowed":["fast","long"]}`)
	id := str(item.v, "id")
	if id == "" {
		t.Fatal(item.body)
	}
	op(400, "PATCH", "apps/default", `{"disabled":true}`)
	op(400, "PATCH", "apps/editor", `{"ward_issuer":"https://wrong.example","ward_app_id":"editor"}`)
	op(200, "PATCH", "apps/editor", `{"ward_issuer":"https://ward.example","ward_app_id":"editor"}`)
	op(200, "GET", "apps?limit=1", "")
	create := func(extra string) reply {
		return op(201, "POST", "keys", `{"member":"root","application":"editor"`+extra+"}")
	}
	k := create("")
	broad := str(k.v, "key")
	short := str(create(`,"allowed":["fast","other"]`).v, "key")
	blocked := create(`,"allowed":[]`)
	if str(k.v, "record", "application_id") != id {
		t.Fatal("application binding lost")
	}
	check := func(key string, n int) {
		t.Helper()
		r := h.must(200, h.call(key, "GET", "/v1/models", ""))
		if len(list(r.v, "data")) != n || strings.Contains(r.body, "other") {
			t.Fatal(r.body)
		}
	}
	check(broad, 2)
	check(short, 1)
	check(str(blocked.v, "key"), 0)
	op(200, "PATCH", "keys/"+str(blocked.v, "record", "id"), `{"inherit":true}`)
	check(str(blocked.v, "key"), 2)
	h.must(403, h.call(short, "POST", "/v1/chat/completions", `{"model":"long","messages":[]}`))
	h.must(403, h.call(short, "POST", "/v1/embeddings", `{"model":"long","input":"a"}`))
	h.must(404, h.call(short, "POST", "/v1/messages/count_tokens", `{"model":"long","messages":[]}`))
	h.must(403, h.call(short, "POST", "/v1/responses", `{"model":"p/upstream","input":"a"}`))
	op(200, "PUT", "budgets/application:editor", `{"limits":[{"window":"day","max":"5"}]}`)
	principal, err := h.st.Access(t.Context(), str(k.v, "record", "id"))
	if err != nil || len(principal.Limits["application:"+id]) != 1 {
		t.Fatal("missing application policy", err)
	}
	op(200, "PATCH", "apps/"+id, `{"ward_issuer":"","ward_app_id":"","allowed":["long"]}`)
	check(broad, 1)
	check(short, 0)
	r := h.must(200, h.call(broad, "GET", "/weir/v1/me/budgets", ""))
	if !strings.Contains(r.body, "application:"+id) {
		t.Fatal(r.body)
	}
	r = h.must(200, h.call(broad, "GET", "/weir/v1/me/keys", ""))
	if len(list(r.v, "keys")) != 3 {
		t.Fatal("cross application key list", r.body)
	}
	aid, _ := uuid.Parse(id)
	if err := h.st.InsertUsage(t.Context(), []persistence.Usage{
		{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &aid, MemberID: &h.root.ID, Status: 200},
		{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &app.DefaultID, MemberID: &h.root.ID, Status: 200},
	}); err != nil {
		t.Fatal(err)
	}
	r = h.must(200, h.call(short, "GET", "/weir/v1/me/usage?application=default&by=application", ""))
	if r.v["total_requests"] != float64(1) || !strings.Contains(r.body, id) {
		t.Fatal(r.body)
	}
	r = op(200, "GET", "usage/recent?application=editor", "")
	if len(list(r.v, "requests")) != 1 {
		t.Fatal(r.body)
	}
	op(200, "PATCH", "apps/editor", `{"allowed":[]}`)
	check(broad, 0)
	op(200, "PATCH", "apps/editor", `{"disabled":true}`)
	h.must(401, h.call(broad, "GET", "/v1/models", ""))
	op(400, "DELETE", "apps/editor", "")
	op(201, "POST", "apps", `{"name":"spare"}`)
	op(204, "DELETE", "apps/spare", "")
}

// trustedWard knows one ward app, as ward would with its secret key.
type trustedWard struct{}

func (trustedWard) VerifyApp(_ context.Context, issuer, id string) error {
	if issuer != "https://ward.example" || id != "editor" {
		return domain.ErrInvalid
	}
	return nil
}
