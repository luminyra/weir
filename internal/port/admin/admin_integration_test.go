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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/adapter/catalog/presets"
	"github.com/luminyra/weir/internal/adapter/mcpclient"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/pricing"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/inference"
	appmcp "github.com/luminyra/weir/internal/application/mcp"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/mcp"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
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

type recording chan usage.Record

func (r recording) Record(u usage.Record) { r <- u }

func newHarness(t *testing.T, recorders ...gateway.Recorder) *harness {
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
	mcpClient, err := mcpclient.New(mcpclient.Config{Version: "test", MaxResultBytes: 1 << 20, AllowPrivateNetworks: true})
	if err != nil {
		t.Fatal(err)
	}
	tools := appmcp.NewCatalog(appmcp.CatalogConfig{Client: mcpClient, Logger: logger})
	wire := provider.NewWire()
	router, err := inference.NewRouter(inference.Build(h.data(ctx), wire, clients), inference.RouterOptions{Prices: h.prices, Quota: quota.Reader{}, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	options := gateway.Options{Keys: st, Wire: wire, CredentialSlots: st, CallerSlots: st, Budget: tracker, Logger: logger, KeyCacheTTL: time.Minute,
		MCP: &gateway.MCPOptions{Catalog: tools, Record: func(c mcp.Call) { _ = st.InsertMCPCalls(ctx, []mcp.Call{c}) }}}
	if len(recorders) > 0 {
		options.Recorder = recorders[0]
	}
	h.gw, err = gateway.New(router, options)
	if err != nil {
		t.Fatal(err)
	}
	reload := func(ctx context.Context) error {
		h.gw.Apply(inference.Build(h.data(ctx), wire, clients))
		servers, _ := st.MCPServers(ctx)
		grants, _ := st.MCPGrants(ctx)
		tools.Apply(servers, grants)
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
		Reload: reload, Logger: logger, Tracker: tracker, Notifier: h.alerts, Prices: h.prices, Catalog: h.cat, Syncer: syncCatalog, MCP: tools})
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
	d.Safety, _ = h.st.SafetyPolicies(ctx)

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

func TestKeyDisableAndMove(t *testing.T) {
	h := newHarness(t)
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"dave"}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"erin"}`))
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"dave","name":"cli","allowed":["claude-*"]}`))
	key, id := str(r.v, "key"), str(r.v, "record", "id")
	h.must(200, h.call(key, "GET", "/weir/v1/me", ""))

	// A disabled key is refused like a revoked one, and works again once
	// enabled, with its allowed list.
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"disabled":true}`))
	if r.v["disabled"] != true {
		t.Errorf("disabled key: %s", r.body)
	}
	h.must(401, h.call(key, "GET", "/weir/v1/me", ""))
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"disabled":false}`))
	if r.v["disabled"] == true || len(list(r.v, "allowed")) != 1 {
		t.Errorf("enabled key: %s", r.body)
	}
	h.must(200, h.call(key, "GET", "/weir/v1/me", ""))
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"dave","disabled":true}`))
	if str(r.v, "record", "id") == "" || r.v["record"].(map[string]any)["disabled"] != true {
		t.Errorf("created disabled: %s", r.body)
	}
	h.must(401, h.call(str(r.v, "key"), "GET", "/weir/v1/me", ""))

	// An unknown application is invalid, unlike an unknown key.
	r = h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"application":"nowhere"}`))
	if !strings.Contains(r.body, "names no application") {
		t.Errorf("unknown application: %s", r.body)
	}
	r = h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"dave","application":"nowhere"}`))
	if !strings.Contains(r.body, "names no application") {
		t.Errorf("create in unknown application: %s", r.body)
	}
	h.must(404, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/missing", `{"name":"x"}`))

	// A move is audited with where the key was.
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, `{"member":"erin"}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=1", ""))
	detail, _ := list(r.v, "entries")[0].(map[string]any)["detail"].(map[string]any)
	dave := str(h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/members/dave", "")).v, "id")
	erin := str(h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/members/erin", "")).v, "id")
	if detail["member_id"] != erin || detail["previous_member_id"] != dave || detail["disabled"] != false {
		t.Errorf("move audit: %s", r.body)
	}

	// The caller's own key can be neither disabled nor moved.
	self := str(h.must(200, h.call(h.admin, "GET", "/weir/v1/me", "")).v, "key", "id")
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+self, `{"disabled":true}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"boss","role":"admin"}`))
	r = h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+self, `{"member":"boss"}`))
	if !strings.Contains(r.body, "cannot move the current key") {
		t.Errorf("move own key: %s", r.body)
	}
	h.must(200, h.call(h.admin, "GET", "/weir/v1/me", ""))
}

func TestMemberChangesAudited(t *testing.T) {
	h := newHarness(t)
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"frank"}`))
	id := str(r.v, "id")
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/members/frank", `{"disabled":true}`))
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/members/frank", `{"role":"king"}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/projects", `{"name":"labs"}`))
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/projects/labs", `{"description":"x"}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/projects/labs", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/members/frank", ""))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=100", ""))
	var got []string
	for _, e := range list(r.v, "entries") {
		if res := str(e, "resource"); res == "member" || res == "project" {
			got = append(got, str(e, "action")+" "+res)
		}
		if str(e, "resource") == "member" && str(e, "resource_id") != id {
			t.Errorf("entry of another member: %v", e)
		}
	}
	slices.Reverse(got)
	want := []string{"create member", "update member", "create project", "update project", "delete project", "delete member"}
	if !slices.Equal(got, want) {
		t.Errorf("audit %v, want %v", got, want)
	}

	entries := func(query string) int {
		t.Helper()
		return len(list(h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=100&"+query, "")).v, "entries"))
	}
	boss := str(h.must(200, h.call(h.admin, "GET", "/weir/v1/me", "")).v["member"].(map[string]any), "id")
	today, tomorrow := time.Now().UTC().Format(time.DateOnly), time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
	for query, want := range map[string]int{
		"resource=project": 3, "resource=member&action=update": 1, "action=grant": 0,
		"resource=project&actor=" + boss: 3, "actor=" + id: 0,
		"resource=project&from=" + today + "&to=" + tomorrow: 3, "from=" + tomorrow: 0, "to=2020-01-01T00:00:00Z": 0,
	} {
		if got := entries(query); got != want {
			t.Errorf("audit?%s has %d entries, want %d", query, got, want)
		}
	}
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/audit?actor=nobody", ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/audit?from=yesterday", ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/audit?to=soon", ""))
}

// TestChangesAudited checks that the changes of applications, proxies,
// budgets and alert endpoints each leave an audit entry, written in the
// change's transaction, and that the application commands keep their
// workspace revision.
func TestChangesAudited(t *testing.T) {
	h := newHarness(t)
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/apps", `{"name":"tool"}`))
	revision := r.v["revision"]
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/apps/tool", `{"max_concurrency":2}`))
	if r.v["max_concurrency"] != float64(2) || r.v["revision"] == revision {
		t.Errorf("update app: %s", r.body)
	}
	h.must(400, h.call(h.admin, "PATCH", "/weir/v1/admin/apps/tool", `{"allowed_providers":"all"}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/proxies", `{"name":"tokyo","url":"http://127.0.0.1:9"}`))
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/proxies/tokyo", `{"name":"osaka"}`))
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/application:tool", `{"limits":[{"window":"day","max":"1"}]}`))
	h.must(400, h.call(h.admin, "DELETE", "/weir/v1/admin/apps/tool", "")) // its budget first
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/budgets/application:tool", ""))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"ops","url":"https://hooks.example.com/x","format":"feishu"}`))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/alerts/ops", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/proxies/osaka", ""))
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/apps/tool", ""))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/audit?limit=100", ""))
	var got []string
	for _, e := range list(r.v, "entries") {
		switch str(e, "resource") {
		case "application", "proxy", "budget", "alert":
			got = append(got, str(e, "action")+" "+str(e, "resource"))
		}
	}
	slices.Reverse(got)
	want := []string{"create application", "update application", "create proxy", "update proxy", "put budget", "delete budget",
		"create alert", "delete alert", "delete proxy", "delete application"}
	if !slices.Equal(got, want) {
		t.Errorf("audit %v, want %v", got, want)
	}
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
	if o := h.must(200, h.call(h.admin, "GET", "/weir/v1/me/key-options", "")); !strings.Contains(o.body, `"chat"`) {
		t.Fatalf("key options: %s", o.body)
	}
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
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"img","kind":"video","targets":[{"provider":"compat","model":"e"}]}`))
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
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"draw","kind":"image","targets":[{"provider":"compat","model":"gpt-image"}]}`))
	if str(r.v, "kind") != "image" {
		t.Errorf("image route %s", r.body)
	}
	h.must(204, h.call(h.admin, "DELETE", "/weir/v1/admin/routes/draw", ""))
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
	if ts := list(r.v, "targets"); len(ts) != 1 || ts[0].(map[string]any)["partial"] != true {
		t.Errorf("without an output price: %s", r.body)
	}
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/models/m2", `{"price":{"rates":{"input_tokens":"1","output_tokens":"2"}}}`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/models/unpriced", ""))
	if ts := list(r.v, "targets"); len(ts) != 1 || str(ts[0], "refused") != "web_search" || ts[0].(map[string]any)["partial"] != false {
		t.Errorf("without a price for searches: %s", r.body)
	}
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/models/m2", `{"price":{"rates":{"input_tokens":"1","output_tokens":"2","web_search_calls":"10000"}}}`))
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
	if n := len(list(r.v, "entries")); n != 29 {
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
	project := uuid.MustParse(str(h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/projects/p", "")).v, "id"))
	today, tomorrow := now.Format("2006-01-02"), now.AddDate(0, 0, 1).Format("2006-01-02")
	if err := h.st.InsertUsage(ctx, []persistence.Usage{{ID: uuid.NewV7(), CreatedAt: now, MemberID: &h.root.ID, ProjectID: &project, KeyID: "x", Session: "of-p", Status: 200}}); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{"project=p": 1, "project=p&from=" + today + "&to=" + tomorrow: 1, "project=p&to=" + today: 0, "from=" + tomorrow: 0, "from=" + today: 3} {
		r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?"+query, ""))
		if n := len(list(r.v, "requests")); n != want {
			t.Errorf("recent of %s: %d requests, want %d", query, n, want)
		}
	}
	h.must(404, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?project=nope", ""))
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?from=yesterday", ""))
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

// An application reads what its own end users used, over all of its keys
// and of no other application.
func TestEndUserUsage(t *testing.T) {
	h := newHarness(t)
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/members", `{"name":"dave"}`))
	type owner struct{ app, own, member string }
	owners := map[string]owner{}
	var rows []persistence.Usage
	now := time.Now().UTC()
	for i, name := range []string{"notes", "maps"} {
		id := str(h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/apps", `{"name":"`+name+`"}`)).v, "id")
		r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"dave","application":"`+name+`","end_users":true}`))
		if r.v["record"].(map[string]any)["end_users"] != true {
			t.Errorf("key: %s", r.body)
		}
		member := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"member":"dave","application":"`+name+`"}`))
		owners[name] = owner{id, str(r.v, "key"), str(member.v, "key")}
		app := uuid.MustParse(id)
		for j, endUser := range []string{"u-1", "u-2", "u-2", ""} {
			// Of members other than the key's: they are the application's.
			rows = append(rows, persistence.Usage{ID: uuid.NewV7(), CreatedAt: now, MemberID: &h.root.ID, ApplicationID: &app, EndUser: endUser,
				Resource: []string{"r1", "r1", "r2", ""}[j], InputTokens: int64(10 * j),
				UpstreamModel: "m" + strconv.Itoa(j), Status: 200, Cost: toll.Amount(1000 * (i*10 + 1))})
		}
	}
	if err := h.st.InsertUsage(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
	const path = "/weir/v1/me/end-users/usage"
	notes := owners["notes"]
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/application:notes", `{"limits":[{"window":"day","max":"8"}]}`))
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/budgets/resources:notes", `{"limits":[{"window":"day","max":"0.25"},{"window":"week","max":"1.20"}]}`))
	for _, bad := range []string{"resource=r1", "resource=&end_user=u-2", "resource=a%20b&end_user=u-2", "resource=r1&resource=r2&end_user=u-2", "resource=r1&end_user=u-1&end_user=u-2"} {
		h.must(400, h.call(notes.own, "GET", path+"?"+bad, ""))
	}
	filtered := h.must(200, h.call(notes.own, "GET", path+"?end_user=u-2&resource=r1", ""))
	if rows := list(filtered.v, "rows"); len(rows) != 1 || str(rows[0], "group") != "u-2" || rows[0].(map[string]any)["input_tokens"] != float64(10) || str(filtered.v, "resource") != "r1" || str(filtered.v, "daily_limit") != "0.25" || str(filtered.v, "total_cost") != "0.000001" || filtered.v["total_requests"] != float64(1) {
		t.Errorf("per-resource usage: %s", filtered.body)
	}
	empty := h.must(200, h.call(notes.own, "GET", path+"?end_user=u-1&resource=r2", ""))
	if str(empty.v, "resource") != "r2" || empty.v["total_requests"] != float64(0) {
		t.Errorf("absent resource: %s", empty.body)
	}
	r := h.must(200, h.call(notes.own, "GET", path+"?limit=1&application=maps", ""))
	if rows := list(r.v, "rows"); len(rows) != 1 || str(rows[0], "group") != "u-1" || r.v["total_cost"] != "0.000001" || str(r.v, "next") == "" {
		t.Errorf("first page: %s", r.body)
	}
	r = h.must(200, h.call(notes.own, "GET", path+"?limit=1&after="+str(r.v, "next"), ""))
	if rows := list(r.v, "rows"); len(rows) != 1 || str(rows[0], "group") != "u-2" || r.v["total_requests"] != float64(2) || r.v["next"] != nil {
		t.Errorf("second page: %s", r.body)
	}
	r = h.must(200, h.call(notes.own, "GET", path+"?by=day&split=model&end_user=u-2", ""))
	if rows := list(r.v, "rows"); len(rows) != 2 || str(rows[0], "group") != now.Format(time.DateOnly) || r.v["total_requests"] != float64(2) {
		t.Errorf("one by day: %s", r.body)
	}
	if r = h.must(200, h.call(notes.own, "GET", path+"?by=model", "")); r.v["total_requests"] != float64(3) {
		t.Errorf("by model: %s", r.body)
	}
	for _, bad := range []string{"by=member", "split=key", "end_user=a%20b", "after=x", "limit=0", "from=yesterday"} {
		h.must(400, h.call(notes.own, "GET", path+"?"+bad, ""))
	}
	h.must(403, h.call(notes.member, "GET", path, ""))
	h.must(403, h.call(h.admin, "GET", path, ""))
	h.must(401, h.call("", "GET", path, ""))
	h.must(400, h.call(notes.own, "GET", "/weir/v1/me/usage?by=end_user", ""))
	h.must(403, h.call(notes.own, "GET", "/weir/v1/admin/usage", ""))

	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=end_user&application=maps", ""))
	if rows := list(r.v, "rows"); len(rows) != 2 || str(rows[0], "group") != "u-1" || str(rows[1], "group") != "u-2" {
		t.Errorf("admin by end user: %s", r.body)
	}
	if r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=model&application=maps&end_user=u-1", "")); r.v["total_requests"] != float64(1) {
		t.Errorf("admin of one: %s", r.body)
	}
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/usage?by=end_user", ""))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?application=notes&end_user=u-2", ""))
	if reqs := list(r.v, "requests"); len(reqs) != 2 || str(reqs[0], "end_user") != "u-2" {
		t.Errorf("recent: %s", r.body)
	}
	h.must(400, h.call(h.admin, "GET", "/weir/v1/admin/usage/recent?end_user=u-2", ""))

	// A key becomes the application's own, and a member's again.
	id := strings.Split(notes.member, "_")[1]
	for _, on := range []bool{true, false} {
		h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/keys/"+id, fmt.Sprintf(`{"end_users":%t}`, on)))
		if r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/keys/"+id, "")); (r.v["end_users"] == true) != on {
			t.Errorf("end_users %t: %s", on, r.body)
		}
		h.must(map[bool]int{true: 200, false: 403}[on], h.call(notes.member, "GET", path, ""))
	}
}

func TestAlertEndpoints(t *testing.T) {
	h := newHarness(t)
	r := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/alerts", `{"name":"ops","url":"https://hooks.example.com/secret/path?token=t"}`))
	ep := r.v["endpoint"].(map[string]any)
	if !strings.HasPrefix(str(r.v, "secret"), "whsec_") || str(ep, "format") != "standard" || ep["has_secret"] != true ||
		str(ep, "url") != "https://hooks.example.com/…" || strings.Contains(r.body, "token=t") || ep["enabled"] != false {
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

	// A disabled endpoint is tested, then enabled.
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/alerts/ops/test", ""))
	if r.v["ok"] != true || len(h.alerts.tested) != 1 {
		t.Errorf("test of a disabled endpoint: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/alerts/ops", `{"enabled":true}`))
	if r.v["endpoint"].(map[string]any)["enabled"] != true {
		t.Errorf("enable: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/alerts/ops/test", ""))
	if r.v["ok"] != true || len(h.alerts.tested) != 2 || h.alerts.tested[1].URL != "https://hooks.example.com/secret/path?token=t" {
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

func TestApplicationProviderGrants(t *testing.T) {
	h := newHarness(t)
	var outsideCalls atomic.Int32
	var backupDown atomic.Bool
	newUpstream := func(name string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if name == "outside" {
				outsideCalls.Add(1)
			}
			if strings.HasSuffix(r.URL.Path, "/count_tokens") {
				_, _ = io.WriteString(w, `{"input_tokens":7}`)
				return
			}
			if name == "primary" || (name == "backup" && backupDown.Load()) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":{"message":"upstream model unavailable"}}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, name)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	admin := func(want int, method, path, body string) reply {
		t.Helper()
		return h.must(want, h.call(h.admin, method, "/weir/v1/admin/"+path, body))
	}
	providers := make(map[string]string)
	for _, name := range []string{"primary", "backup", "outside"} {
		url := newUpstream(name).URL
		resp := admin(201, "POST", "providers", fmt.Sprintf(`{"name":%q,"preset":"openai-compatible","endpoints":{"openai":%q,"anthropic":%q}}`, name, url, url))
		providers[name] = str(resp.v, "id")
	}
	admin(201, "POST", "routes", `{"name":"inside","targets":[{"provider":"primary","model":"m","priority":30},{"provider":"outside","model":"m","priority":20},{"provider":"backup","model":"m","priority":10}]}`)
	admin(201, "POST", "routes", `{"name":"nested","targets":[{"route":"inside"}]}`)
	admin(201, "POST", "routes", `{"name":"outside-only","targets":[{"provider":"outside","model":"m"}]}`)
	admin(201, "POST", "routes", `{"name":"embedding-outside","kind":"embedding","targets":[{"provider":"outside","model":"m"}]}`)
	admin(400, "POST", "apps", `{"name":"bad-grant","allowed_providers":["not-a-uuid"]}`)
	admin(400, "POST", "apps", `{"name":"null-grant","allowed_providers":null}`)
	admin(400, "POST", "apps", `{"name":"stale-grant","allowed_providers":["00000000-0000-4000-8000-000000000042"]}`)
	created := admin(201, "POST", "apps", fmt.Sprintf(`{"name":"restricted","allowed":["*"],"allowed_providers":[%q,%q]}`, providers["primary"], providers["backup"]))
	if got := list(created.v, "allowed_providers"); len(got) != 2 {
		t.Fatal(created.body)
	}
	key := str(admin(201, "POST", "keys", `{"member":"root","application":"restricted","admin":true}`).v, "key")
	// Even an inference key with admin privileges obeys its application's pool grants.
	for _, path := range []string{"/v1/models", "/v1beta/models"} {
		models := h.must(200, h.call(key, "GET", path, ""))
		if strings.Contains(models.body, "outside-only") || !strings.Contains(models.body, "nested") {
			t.Fatal(models.body)
		}
	}

	const generate = "/v1/chat/completions"
	const payload = `{"model":"nested","messages":[{"role":"user","content":"hello"}]}`
	result := h.must(200, h.call(key, "POST", generate, payload))
	if !strings.Contains(result.body, `"content":"backup"`) {
		t.Fatal(result.body)
	}
	backupDown.Store(true)
	h.must(404, h.call(key, "POST", generate, payload))
	h.must(403, h.call(key, "POST", generate, `{"model":"outside/m","messages":[{"role":"user","content":"test"}]}`))
	h.must(403, h.call(key, "POST", "/v1/embeddings", `{"model":"embedding-outside","input":"hello"}`))
	const counting = "/v1/messages/count_tokens"
	h.must(404, h.call(key, "POST", counting, `{"model":"outside-only","messages":[]}`))
	count := h.must(200, h.call(key, "POST", counting, payload))
	if count.v["input_tokens"] != float64(7) || outsideCalls.Load() != 0 {
		t.Fatalf("count: %s; calls to the excluded provider: %d", count.body, outsideCalls.Load())
	}

	// Changing grants affects the very next call with an already-used key.
	admin(200, "PATCH", "apps/restricted", `{"allowed_providers":[]}`)
	models := h.must(200, h.call(key, "GET", "/v1/models", ""))
	if data := list(models.v, "data"); len(data) != 0 {
		t.Fatal(models.body)
	}
	h.must(403, h.call(key, "POST", generate, payload))
	admin(200, "PATCH", "apps/restricted", `{"allowed_providers":["*"]}`)
	h.must(200, h.call(key, "POST", generate, `{"model":"outside-only","messages":[{"role":"user","content":"hello"}]}`))
	if outsideCalls.Load() != 1 {
		t.Fatalf("expected one authorized call, got %d", outsideCalls.Load())
	}

	endpoint := newUpstream("spare").URL
	body := fmt.Sprintf(`{"name":"spare","preset":"openai-compatible","endpoints":{"openai":%q}}`, endpoint)
	spare := admin(201, "POST", "providers", body)
	admin(200, "PATCH", "apps/restricted", fmt.Sprintf(`{"allowed_providers":[%q]}`, str(spare.v, "id")))
	const direct = `{"model":"spare/m","messages":[{"role":"user","content":"hello"}]}`
	h.must(200, h.call(key, "POST", generate, direct))
	admin(204, "DELETE", "providers/spare", "")
	admin(201, "POST", "providers", body)
	h.must(403, h.call(key, "POST", generate, direct))
}

func TestCallerConcurrencyScopes(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var unblock sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(up.Close)
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })

	admin := func(want int, method, path, body string) reply {
		t.Helper()
		return h.must(want, h.call(h.admin, method, "/weir/v1/admin/"+path, body))
	}
	admin(201, "POST", "apps", `{"name":"editor","allowed":["*"],"max_concurrency":1}`)
	admin(201, "POST", "members", `{"name":"one","max_concurrency":1}`)
	admin(201, "POST", "members", `{"name":"two"}`)
	one := admin(201, "POST", "keys", `{"member":"one","application":"editor","max_concurrency":1}`)
	sibling := admin(201, "POST", "keys", `{"member":"one","application":"editor"}`)
	neighbor := admin(201, "POST", "keys", `{"member":"two","application":"editor"}`)
	admin(201, "POST", "providers", fmt.Sprintf(`{"name":"upstream","preset":"openai-compatible","endpoints":{"openai":%q}}`, up.URL))
	admin(201, "POST", "routes", `{"name":"chat","targets":[{"provider":"upstream","model":"m"}]}`)
	admin(400, "PATCH", "members/one", `{"max_concurrency":-1}`)
	admin(400, "PATCH", "apps/editor", `{"max_concurrency":-1}`)
	admin(400, "PATCH", "keys/"+str(one.v, "record", "id"), `{"max_concurrency":-1}`)

	const path = "/v1/chat/completions"
	const payload = `{"model":"chat","messages":[{"role":"user","content":"hello"}]}`
	key := str(one.v, "key")
	done := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, "POST", h.srv.URL+path, strings.NewReader(payload))
		if err != nil {
			done <- err
			return
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- err
			return
		}
		defer res.Body.Close()
		_, err = io.Copy(io.Discard, res.Body)
		if err == nil && res.StatusCode != http.StatusOK {
			err = fmt.Errorf("first request ended with HTTP %d", res.StatusCode)
		}
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first request never reached upstream: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check := func(k, scope string) {
		t.Helper()
		res := h.must(429, h.call(k, "POST", path, payload))
		if !strings.Contains(res.body, "the "+scope+" is at its concurrency limit") {
			t.Fatal(res.body)
		}
	}
	check(str(neighbor.v, "key"), "application")
	admin(200, "PATCH", "apps/editor", `{"max_concurrency":2}`)
	check(str(sibling.v, "key"), "member")
	admin(200, "PATCH", "members/one", `{"max_concurrency":2}`)
	check(key, "key")

	unblock.Do(func() { close(release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h.must(200, h.call(key, "POST", path, payload))
}

func TestQueueWaitAndCapacity(t *testing.T) {
	records := make(recording, 8)
	h := newHarness(t, records)
	up := fakeUpstream(t)
	created := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", fmt.Sprintf(`{"name":"queue-up","preset":"openai-compatible","endpoints":{"openai":%q},"credentials":[{"label":"default","secret":"sk-test","max_concurrency":1}]}`, up.URL+"/v1")))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"invalid-queue","queue_limit":1,"targets":[{"provider":"queue-up","model":"m"}]}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"queued","queue_limit":1,"queue_wait_ms":4000,"targets":[{"provider":"queue-up","model":"m"}]}`))
	providerID, err := uuid.Parse(str(created.v, "id"))
	if err != nil {
		t.Fatal(err)
	}
	creds, err := h.st.Credentials(t.Context(), providerID)
	if err != nil || len(creds) != 1 {
		t.Fatalf("credentials: %v", err)
	}
	id := creds[0].ID
	block := func() func() {
		t.Helper()
		_, release, err := h.st.HoldCredential(t.Context(), id, time.Time{})
		if err != nil || release == nil {
			t.Fatalf("occupy credential slot: %v", err)
		}
		release = sync.OnceFunc(release)
		t.Cleanup(release)
		return release
	}
	const path = "/v1/chat/completions"
	const body = `{"model":"queued","messages":[{"role":"user","content":"ping"}]}`
	const statusPath = "/weir/v1/admin/routes/queued/status"
	waitForDepth := func(want float64) {
		t.Helper()
		for i := 0; i < 150; i++ {
			if status := h.must(200, h.call(h.admin, "GET", statusPath, "")); status.v["queued"] == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("did not observe queue depth %.0f", want)
	}
	start := func(ctx context.Context) <-chan int {
		done := make(chan int, 1)
		go func() {
			req, err := http.NewRequestWithContext(ctx, "POST", h.srv.URL+path, strings.NewReader(body))
			if err != nil {
				done <- 0
				return
			}
			req.Header.Set("Authorization", "Bearer "+h.admin)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				done <- 0
				return
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
			done <- resp.StatusCode
		}()
		return done
	}
	release := block()
	done := start(t.Context())
	waitForDepth(1)
	full := h.must(429, h.call(h.admin, "POST", path, body))
	if !strings.Contains(full.body, "queue is full") {
		t.Fatal(full.body)
	}
	release()
	if status := <-done; status != 200 {
		t.Fatalf("parked request did not get a slot: %d", status)
	}
	waitForDepth(0)
	first, second := <-records, <-records
	if first.ErrorKind != "route_queue_full" || !slices.ContainsFunc(second.RoutingEvents, func(e usage.RoutingEvent) bool {
		return e.Action == "wait" && e.WaitMillis > 0
	}) {
		t.Fatalf("unexpected routing records: %s %+v", first.ErrorKind, second.RoutingEvents)
	}

	release = block()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := start(ctx)
	waitForDepth(1)
	cancel()
	if status := <-canceled; status != 0 {
		t.Fatalf("canceled wait returned HTTP %d", status)
	}
	waitForDepth(0)
	h.must(200, h.call(h.admin, "PATCH", "/weir/v1/admin/routes/queued", `{"queue_wait_ms":100}`))
	timed := h.must(429, h.call(h.admin, "POST", path, body))
	if !strings.Contains(timed.body, "timed out waiting") {
		t.Fatal(timed.body)
	}
	waitForDepth(0)
	release()
	h.must(200, h.call(h.admin, "POST", path, body))
}

func TestLeastLoadedCredential(t *testing.T) {
	h := newHarness(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, name)
	}))
	t.Cleanup(up.Close)
	created := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", fmt.Sprintf(`{"name":"pool","preset":"openai-compatible","endpoints":{"openai":%q},"credentials":[{"label":"heavy","secret":"heavy","max_concurrency":2,"weight":100000},{"label":"light","secret":"light","max_concurrency":2}]}`, up.URL)))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"nested","strategy":"least_loaded","stickiness":"off","targets":[{"provider":"pool","model":"m"}]}`))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"outer","stickiness":"off","targets":[{"route":"nested"}]}`))
	providerID, err := uuid.Parse(str(created.v, "id"))
	if err != nil {
		t.Fatal(err)
	}
	creds, err := h.st.Credentials(t.Context(), providerID)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(creds, func(c upstream.Credential) bool { return c.Label == "heavy" })
	if i < 0 {
		t.Fatal("heavy credential is missing")
	}
	heavy := creds[i]
	_, release, err := h.st.HoldCredential(t.Context(), heavy.ID, time.Time{})
	if err != nil || release == nil {
		t.Fatalf("occupy heavy slot: %v", err)
	}
	defer release()
	resp := h.must(200, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"outer","messages":[{"role":"user","content":"hello"}]}`))
	if !strings.Contains(resp.body, `"content":"light"`) {
		t.Fatal(resp.body)
	}
}

func TestRecentRoutingActivity(t *testing.T) {
	records := make(recording, 3)
	h := newHarness(t, records)
	create := func(path, body string) {
		t.Helper()
		h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/"+path, body))
	}
	makeUpstream := func(rateLimited bool) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if rateLimited {
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(429)
				_, _ = io.WriteString(w, `{"error":{"message":"upstream private diagnostic","type":"rate_limit_error"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	create("providers", fmt.Sprintf(`{"name":"primary","preset":"openai-compatible","credential":"tok1","endpoints":{"openai":%q}}`, makeUpstream(true).URL))
	create("providers", fmt.Sprintf(`{"name":"backup","preset":"openai-compatible","credential":"tok2","endpoints":{"openai":%q}}`, makeUpstream(false).URL))
	create("routes", `{"name":"chat","targets":[{"provider":"primary","model":"m","priority":10},{"provider":"backup","model":"m"}]}`)
	batch := make([]usage.Record, 0, 2)
	for _, want := range []struct{ action, reason string }{{"retry", "rate_limit"}, {"skip", "rate_limit_cooldown"}} {
		h.must(200, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"private prompt"}]}`))
		select {
		case rec := <-records:
			if rec.Provider != "backup" || len(rec.RoutingEvents) != 1 {
				t.Fatalf("unexpected routing record: %+v", rec)
			}
			e := rec.RoutingEvents[0]
			if e.Provider != "primary" || e.Action != want.action || e.Reason != want.reason {
				t.Fatalf("routing event: %+v, wanted %+v", e, want)
			}
			batch = append(batch, rec)
		case <-time.After(2 * time.Second):
			t.Fatal("request was not recorded")
		}
	}
	if err := h.st.InsertUsage(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	capacity := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/capacity", ""))
	capacities := list(capacity.v, "credentials")
	if len(capacities) != 2 {
		t.Fatal(capacity.body)
	}
	for _, raw := range capacities {
		item := raw.(map[string]any)
		if _, tracked := item["in_flight"]; tracked {
			t.Fatal("uncapped credential appeared to have a measured value", capacity.body)
		}
	}
	const recent = "/weir/v1/admin/routing/recent"
	got := h.must(200, h.call(h.admin, "GET", recent+"?route=chat", ""))
	if len(list(got.v, "requests")) != 2 || !strings.Contains(got.body, "rate_limit_cooldown") || !strings.Contains(got.body, `"action":"retry"`) {
		t.Fatal(got.body)
	}
	for _, secret := range []string{"tok1", "tok2", "private prompt", "upstream private diagnostic"} {
		if strings.Contains(got.body, secret) || strings.Contains(capacity.body, secret) {
			t.Fatalf("operational report disclosed %s", secret)
		}
	}
	unknown := h.must(200, h.call(h.admin, "GET", recent+"?route=other", ""))
	if len(list(unknown.v, "requests")) != 0 {
		t.Fatal(unknown.body)
	}
	key := str(h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/keys", `{"name":"limited","member":"root"}`)).v, "key")
	h.must(403, h.call(key, "GET", recent, ""))
	h.must(403, h.call(key, "GET", "/weir/v1/admin/capacity", ""))
}

func TestCredentialConcurrency(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	started := make(chan string, 4)
	release := make(chan struct{})
	var unblock sync.Once
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case started <- r.Header.Get("Authorization"):
		case <-r.Context().Done():
			return
		}
		select {
		case <-release:
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(up.Close)
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })

	admin := func(status int, method, path, body string) reply {
		t.Helper()
		return h.must(status, h.call(h.admin, method, "/weir/v1/admin/"+path, body))
	}
	admin(201, "POST", "providers", fmt.Sprintf(`{"name":"pool","preset":"openai-compatible","endpoints":{"openai":%q},"credentials":[{"label":"one","secret":"key-1","max_concurrency":1},{"label":"two","secret":"key-2"}]}`, up.URL))
	admin(400, "PATCH", "providers/pool/credentials/two", `{"max_concurrency":-1}`)
	record := admin(200, "PATCH", "providers/pool/credentials/two", `{"max_concurrency":1}`)
	if record.v["max_concurrency"] != float64(1) {
		t.Fatal(record.body)
	}
	for _, name := range []string{"a", "b"} {
		admin(201, "POST", "routes", fmt.Sprintf(`{"name":%q,"targets":[{"provider":"pool","model":%q}]}`, name, name))
	}

	// A second gateway with the same database must see the first one's slots.
	wire := provider.NewWire()
	router, err := inference.NewRouter(inference.Build(h.data(ctx), wire, clients), inference.RouterOptions{Prices: h.prices})
	if err != nil {
		t.Fatal(err)
	}
	other, err := gateway.New(router, gateway.Options{Keys: h.st, Wire: wire, CredentialSlots: h.st})
	if err != nil {
		t.Fatal(err)
	}
	otherServer := httptest.NewServer(other)
	t.Cleanup(otherServer.Close)
	t.Cleanup(cancel)

	type result struct {
		status int
		body   string
		retry  string
		err    error
	}
	request := func(url, model string) result {
		req, err := http.NewRequestWithContext(ctx, "POST", url+"/v1/chat/completions",
			strings.NewReader(fmt.Sprintf(`{"model":%q,"stream":true,"messages":[{"role":"user","content":"test"}]}`, model)))
		if err != nil {
			return result{err: err}
		}
		req.Header.Set("Authorization", "Bearer "+h.admin)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return result{err: err}
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return result{resp.StatusCode, string(b), resp.Header.Get("Retry-After"), err}
	}
	replies := make(chan result, 2)
	go func() { replies <- request(h.srv.URL, "a") }()
	awaitStart := func() string {
		t.Helper()
		select {
		case name := <-started:
			return name
		case res := <-replies:
			t.Fatalf("request ended before reaching upstream: %+v", res)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return ""
	}
	first := awaitStart()
	go func() { replies <- request(otherServer.URL, "b") }()
	if second := awaitStart(); first == second {
		t.Fatal("the second gateway reused a credential whose stream is still in flight")
	}
	checkCapacity := func(want float64) {
		t.Helper()
		r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/capacity", ""))
		items := list(r.v, "credentials")
		if len(items) != 2 {
			t.Fatal(r.body)
		}
		for _, raw := range items {
			item := raw.(map[string]any)
			if item["in_flight"] != want || item["max_concurrency"] != float64(1) {
				t.Fatal(r.body)
			}
		}
	}
	checkCapacity(1)
	if res := request(otherServer.URL, "a"); res.status != 429 || res.retry != "1" || res.err != nil {
		t.Fatalf("while both credentials are busy: %+v", res)
	}
	unblock.Do(func() { close(release) })
	for range 2 {
		if res := <-replies; res.status != 200 || !strings.Contains(res.body, "[DONE]") || res.err != nil {
			t.Fatalf("stream did not finish: %+v", res)
		}
	}
	if res := request(otherServer.URL, "a"); res.status != 200 || res.err != nil {
		t.Fatalf("credential capacity was not released: %+v", res)
	}
	checkCapacity(0)
}

// trustedWard knows one ward app, as ward would with its secret key.
type trustedWard struct{}

func (trustedWard) VerifyApp(_ context.Context, issuer, id string) error {
	if issuer != "https://ward.example" || id != "editor" {
		return domain.ErrInvalid
	}
	return nil
}

func TestPresetModels(t *testing.T) {
	h := newHarness(t)
	models, err := presets.Load(7)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.prices.SetPresets(models); err != nil {
		t.Fatal(err)
	}
	r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/presets/models?preset=zhipu", ""))
	got := list(r.v, "models")
	if len(got) == 0 || str(got[0], "preset") != "zhipu" || str(got[0], "currency") != "CNY" || str(got[0], "price_source") != "preset" ||
		got[0].(map[string]any)["listed_price"] == nil || str(got[0], "source") == "" {
		t.Fatalf("models: %s", r.body)
	}
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", `{"name":"glm-cn","preset":"zhipu","credential":"sk-z"}`))
	r = h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/presets/routes", `{"provider":"glm-cn","models":["glm-5.4"]}`))
	if c := list(r.v, "created"); len(c) != 1 || str(c[0], "name") != "glm" {
		t.Errorf("apply: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "POST", "/weir/v1/admin/presets/routes", `{"provider":"glm-cn","models":["glm-5.4"]}`))
	if len(list(r.v, "created")) != 0 || len(list(r.v, "skipped")) != 1 {
		t.Errorf("apply again: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/presets/models?preset=zhipu", ""))
	if rts := got[0].(map[string]any); str(rts, "model") == "glm-5.4" {
		if l := list(list(r.v, "models")[0].(map[string]any), "routes"); len(l) != 1 {
			t.Errorf("routes of the model: %s", r.body)
		}
	}
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/presets/routes", `{"provider":"nope"}`))
	h.must(400, h.call(h.admin, "POST", "/weir/v1/admin/presets/routes", `{`))
	r = h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/catalog/models/zhipu%2Fglm-5.4", ""))
	if r.v["price"] == nil {
		t.Errorf("preset price in the catalog: %s", r.body)
	}
}

// A chat route serves the Decisions API through a provider with a
// decisions endpoint, under the credential's concurrency limit, and
// records its input tokens and cost.
func TestDecisionsTraffic(t *testing.T) {
	records := make(recording, 8)
	h := newHarness(t, records)
	var model atomic.Value
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.UnmarshalRead(r.Body, &body)
		model.Store(r.URL.Path + " " + body.Model + " " + r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"answers":[{"type":"predicate","name":"q","probability":0.7},{"type":"refusal","name":"r"}],`+
			`"usage":{"input_tokens":2000,"input_tokens_details":{"cached_tokens":1000,"cache_write_tokens":0}}}`)
	}))
	t.Cleanup(up.Close)
	created := h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/providers", fmt.Sprintf(
		`{"name":"luna","preset":"openai","endpoints":{"decisions":%q},"credentials":[{"label":"default","secret":"sk-luna","max_concurrency":1}]}`, up.URL+"/v1")))
	h.must(201, h.call(h.admin, "POST", "/weir/v1/admin/routes", `{"name":"decide","targets":[{"provider":"luna","model":"gpt-6-luna"}]}`))
	h.must(200, h.call(h.admin, "PUT", "/weir/v1/admin/models/gpt-6-luna", `{"price":{"rates":{"input_tokens":"0.1","cache_read_tokens":"0.01"}}}`))
	const body = `{"model":"decide","input":"x","questions":[{"type":"predicate","name":"q","instructions":"?"}]}`
	r := h.must(200, h.call(h.admin, "POST", "/v1/decisions", body))
	if str(r.v["answers"].([]any)[1], "type") != "refusal" || model.Load() != "/v1/decisions gpt-6-luna Bearer sk-luna" {
		t.Errorf("decisions: %s via %v", r.body, model.Load())
	}
	rec := <-records
	if rec.ClientDialect != "decisions" || rec.InputTokens != 1000 || rec.CacheReadTokens != 1000 || rec.OutputTokens != 0 ||
		rec.Cost != 110000 || rec.Unpriced || rec.Credential != "default" {
		t.Errorf("record %+v", rec)
	}

	// A busy credential turns the request away like a chat one.
	providerID, err := uuid.Parse(str(created.v, "id"))
	if err != nil {
		t.Fatal(err)
	}
	creds, err := h.st.Credentials(t.Context(), providerID)
	if err != nil || len(creds) != 1 {
		t.Fatalf("credentials: %v", err)
	}
	_, release, err := h.st.HoldCredential(t.Context(), creds[0].ID, time.Time{})
	if err != nil || release == nil {
		t.Fatalf("occupy credential slot: %v", err)
	}
	r = h.call(h.admin, "POST", "/v1/decisions", body)
	release()
	if rec := <-records; r.status/100 == 2 || rec.ErrorKind == "" {
		t.Errorf("busy credential: %d %s %+v", r.status, r.body, rec)
	}
	h.must(200, h.call(h.admin, "POST", "/v1/decisions", body))
	<-records
}
