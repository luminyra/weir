//go:build integration

package weir

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dock"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway"
)

// syncBuffer is a log that tests read while weir writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func call(t *testing.T, key, method, url, body string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, r)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestServe(t *testing.T) {
	dsn := dbtest.URL(t)
	key := safe.GenerateKey()
	dir := t.TempDir()
	catalog := filepath.Join(dir, "prices.json")
	if err := os.WriteFile(catalog, []byte(`[{"model":"up-model","price":{"rates":{"input_tokens":"3","output_tokens":"15"}}}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"WEIR_DATABASE_URL":                  dsn,
		"WEIR_SECRETS_KEY":                   key,
		"WEIR_LISTEN":                        "127.0.0.1:0",
		"WEIR_INTERNAL_ADDRESS":              "127.0.0.1:0",
		"WEIR_USAGE_INTERVAL":                "50ms",
		"WEIR_PRICING_CATALOG_FILE":          catalog,
		"WEIR_RELOAD_INTERVAL":               "1h",
		"WEIR_USAGE_RETENTION":               "8760h",
		"WEIR_ALERTS_ENABLED":                "true",
		"WEIR_ALERTS_ALLOW_PRIVATE_NETWORKS": "true",
		"WEIR_LIFECYCLE_SHUTDOWN_TIMEOUT":    "10s",
		"WEIR_PROBE_INTERVAL":                "50ms",
		"WEIR_MCP_ENABLED":                   "true",
		"WEIR_MCP_ALLOW_PRIVATE_NETWORKS":    "true",
		"WEIR_PROBE_MIN_BACKOFF":             "100ms",
		"WEIR_CATALOG_ALERT":                 "true",
		"WEIR_QUOTA_INTERVAL":                "100ms",
		"WEIR_ADMIN_CORS_ORIGINS":            "https://console.example.com",
		"WEIR_TRUSTED_PROXIES":               "127.0.0.0/8",
	}
	var priceMu sync.Mutex
	inputCost := "0.000002"
	docs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api.json" {
			_, _ = io.WriteString(w, `{"openai":{"models":{"gpt-cat":{"name":"GPT Cat","limit":{"context":400000}}}}}`)
			return
		}
		priceMu.Lock()
		defer priceMu.Unlock()
		_, _ = io.WriteString(w, `{"gpt-cat":{"input_cost_per_token":`+inputCost+`,"output_cost_per_token":0.000008,"litellm_provider":"openai","mode":"chat"}}`)
	}))
	defer docs.Close()
	env["WEIR_CATALOG_MODELS_DEV_URL"] = docs.URL + "/api.json"
	env["WEIR_CATALOG_LITELLM_URL"] = docs.URL + "/prices.json"
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }

	var chatBody atomic.Value
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/usage" {
			_, _ = io.WriteString(w, `{"left":4,"five":{"used":95,"limit":100}}`)
			return
		}
		if r.URL.Path == "/v1/chat/completions" {
			b, _ := io.ReadAll(r.Body)
			chatBody.Store(string(b))
		}
		_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":100,"total_tokens":1100}}`)
	}))
	defer good.Close()
	var refusedOK atomic.Bool
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if refusedOK.Load() {
			_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
			return
		}
		w.WriteHeader(401)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid key","type":"invalid_request_error"}}`)
	}))
	defer refused.Close()
	var alertMu sync.Mutex
	var alertBodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		alertMu.Lock()
		alertBodies = append(alertBodies, string(b))
		alertMu.Unlock()
	}))
	defer hook.Close()
	alerted := func(text string) bool {
		alertMu.Lock()
		defer alertMu.Unlock()
		for _, b := range alertBodies {
			if strings.Contains(b, text) {
				return true
			}
		}
		return false
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	addrs := make(chan map[string]net.Addr, 1)
	log := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, nil, Options{Version: "test", Log: log, Lookup: lookup, Started: func(a map[string]net.Addr) { addrs <- a }})
	}()
	var public, internal string
	select {
	case a := <-addrs:
		public, internal = "http://"+a["public"].String(), "http://"+a["internal"].String()
	case err := <-done:
		t.Fatalf("weir stopped: %v\n%s", err, log.String())
	case <-time.After(30 * time.Second):
		t.Fatalf("weir did not start\n%s", log.String())
	}

	// Bootstrap an admin straight in the database, as weir admin bootstrap
	// does.
	db, err := cask.Open("pgx", cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, _ := safe.ParseKey(key)
	ring, _ := safe.NewKeyring(safe.Key{ID: "1", Secret: raw})
	ring = ring.WithScheme(config.Scheme)
	st := persistence.New(db, ring)
	root := access.Member{Name: "root", Role: access.RoleAdmin}
	if err := st.CreateMember(t.Context(), &root); err != nil {
		t.Fatal(err)
	}
	adminKey, rec, _ := seal.GenerateAPIKey(gateway.KeyPrefix)
	if err := st.CreateKey(t.Context(), &access.Key{ID: rec.ID, Hash: rec.Hash, MemberID: root.ID, Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the admin to be known", func() bool {
		status, _ := call(t, adminKey, "GET", public+"/weir/v1/me", "")
		return status == 200
	})

	testConsoleLogin(t, public, adminKey, root)
	testMCP(t, public, internal, adminKey, log)

	// The console, deployed elsewhere, may call the admin API from its
	// origin; other origins get no CORS headers.
	for origin, want := range map[string]string{"https://console.example.com": "https://console.example.com", "https://evil.example.com": ""} {
		req, _ := http.NewRequest("OPTIONS", public+"/weir/v1/me", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "GET")
		req.Header.Set("Access-Control-Request-Headers", "authorization")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("preflight from %s: Access-Control-Allow-Origin %q, want %q", origin, got, want)
		}
	}

	for _, path := range []string{"/weir/v1/me", "/v1/models"} {
		call(t, "", "GET", public+path+"?key=weir_log_probe&probe=yes", "")
	}
	if got := log.String(); strings.Contains(got, "weir_log_probe") || strings.Count(got, "key=*******") < 2 {
		t.Error("query key was not masked on both APIs")
	}
	// The access log names the client behind the trusted proxy.
	forwarded, _ := http.NewRequest("GET", public+"/v1/models", nil)
	forwarded.Header.Set("X-Forwarded-For", "203.0.113.7")
	if resp, err := http.DefaultClient.Do(forwarded); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	eventually(t, "the client in the access log", func() bool { return strings.Contains(log.String(), "203.0.113.7") })

	// The endpoint comes first: the quota poller alerts once per window.
	if status, body := call(t, adminKey, "POST", public+"/weir/v1/admin/alerts",
		fmt.Sprintf(`{"name":"ops","url":%q,"format":"slack","enabled":true}`, hook.URL+"/hook")); status != 201 {
		t.Fatalf("create alert endpoint: %d %s", status, body)
	}
	for _, p := range []string{
		fmt.Sprintf(`{"name":"good","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-1"}`, good.URL+"/v1"),
		fmt.Sprintf(`{"name":"refused","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-2"}`, refused.URL+"/v1"),
		fmt.Sprintf(`{"name":"bare","preset":"openai-compatible","endpoints":{"openai":%q}}`, refused.URL+"/v1"),
		fmt.Sprintf(`{"name":"relay","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-3",
			"quota":{"kind":"json","url":%q,"balance":"left","low_balance":10,"windows":[{"name":"5h","used":"five.used","limit":"five.limit"}]}}`,
			good.URL+"/v1", good.URL+"/usage"),
	} {
		if status, body := call(t, adminKey, "POST", public+"/weir/v1/admin/providers", p); status != 201 {
			t.Fatalf("create provider: %d %s\n%s", status, body, log.String())
		}
	}
	if status, body := call(t, adminKey, "POST", public+"/weir/v1/admin/routes",
		`{"name":"chat","targets":[{"provider":"refused","model":"up-model","priority":10},{"provider":"good","model":"up-model"}],
		"rewrite":[{"default":{"user":"weir"}}]}`); status != 201 || !strings.Contains(body, `"rewrite":[{"default":{"user":"weir"}}]`) {
		t.Fatalf("create route: %d %s", status, body)
	}
	if status, body := call(t, adminKey, "PATCH", public+"/weir/v1/admin/routes/chat", `{"rewrite":[{"set":{"model":"x"}}]}`); status != 400 || !strings.Contains(body, "model") {
		t.Fatalf("rewrite of the model: %d %s", status, body)
	}
	if status, body := call(t, adminKey, "POST", public+"/weir/v1/admin/alerts/ops/test", ""); status != 200 || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("test alert: %d %s", status, body)
	}
	// $0.005 a day: the request's $0.0045 crosses 80%.
	if status, body := call(t, adminKey, "PUT", public+"/weir/v1/admin/budgets/member:root", `{"limits":[{"window":"day","max":"0.005"}]}`); status != 200 {
		t.Fatalf("budget: %d %s", status, body)
	}
	status, body := call(t, adminKey, "POST", public+"/v1/chat/completions", `{"model":"chat","max_tokens":1,"messages":[{"role":"user","content":"ping"}]}`)
	if status != 200 || !strings.Contains(body, "pong") {
		t.Fatalf("chat: %d %s", status, body)
	}
	if sent, _ := chatBody.Load().(string); !strings.Contains(sent, `"user":"weir"`) {
		t.Errorf("the route's rewrite did not reach the upstream: %s", sent)
	}

	// A provider without credentials is turned off itself.
	if status, body := call(t, adminKey, "POST", public+"/weir/v1/admin/routes", `{"name":"bare","targets":[{"provider":"bare","model":"up-model"}]}`); status != 201 {
		t.Fatalf("create route: %d %s", status, body)
	}
	if status, _ := call(t, adminKey, "POST", public+"/v1/chat/completions", `{"model":"bare","max_tokens":1,"messages":[{"role":"user","content":"ping"}]}`); status != 401 {
		t.Fatalf("bare provider: %d\n%s", status, log.String())
	}
	bareDisabled := func() bool {
		ps, _ := st.Providers(t.Context())
		for _, p := range ps {
			if p.Name == "bare" {
				return p.Disabled
			}
		}
		return false
	}
	eventually(t, "the bare provider to be disabled", bareDisabled)

	// The refused credential is turned off in the database.
	refusedCred := func() upstream.Credential {
		ps, _ := st.Providers(t.Context())
		for _, p := range ps {
			if p.Name == "refused" && len(p.Credentials) == 1 {
				return p.Credentials[0]
			}
		}
		return upstream.Credential{}
	}
	eventually(t, "the credential to be disabled", func() bool {
		c := refusedCred()
		return c.Disabled && strings.Contains(c.DisabledReason, "401")
	})

	eventually(t, "the quota read", func() bool {
		_, body := call(t, adminKey, "GET", public+"/weir/v1/admin/quota", "")
		return strings.Contains(body, `"balance":4`) && strings.Contains(body, `"read_at"`)
	})
	eventually(t, "the alerts", func() bool {
		return alerted("has a balance of 4") && alerted("has used 95% of its 5h allowance") && alerted("weir test alert") && alerted("credential default of provider refused disabled") && alerted("spent 80% of its day budget")
	})

	// The prober finds the credential working again and turns it on.
	refusedOK.Store(true)
	eventually(t, "the credential to be recovered", func() bool {
		return !refusedCred().Disabled && alerted("credential default of provider refused enabled again")
	})
	eventually(t, "the bare provider to be recovered", func() bool {
		return !bareDisabled() && alerted("provider bare enabled again")
	})

	// The catalogs synced at startup; a sync on demand reports a new price.
	eventually(t, "the startup catalog sync", func() bool {
		status, body := call(t, adminKey, "GET", public+"/weir/v1/admin/catalog/models/gpt-cat", "")
		return status == 200 && strings.Contains(body, `"context_window":400000`) && strings.Contains(body, `"input_tokens":"2"`)
	})
	priceMu.Lock()
	inputCost = "0.000003"
	priceMu.Unlock()
	if status, body := call(t, adminKey, "POST", public+"/weir/v1/admin/catalog/sync", ""); status != 200 || !strings.Contains(body, `"repriced":["gpt-cat"]`) {
		t.Fatalf("catalog sync: %d %s", status, body)
	}
	if _, body := call(t, adminKey, "GET", public+"/weir/v1/admin/catalog/models/gpt-cat", ""); !strings.Contains(body, `"input_tokens":"3"`) {
		t.Errorf("synced price: %s", body)
	}
	eventually(t, "the catalog alert", func() bool { return alerted("model catalog changed: litellm: 1 repriced (gpt-cat)") })

	// The usage record is written, priced by the catalog file:
	// 1000 × $3/M + 100 × $15/M = $0.0045.
	eventually(t, "the usage record", func() bool {
		_, body := call(t, adminKey, "GET", public+"/weir/v1/admin/usage?by=route", "")
		var rep struct {
			TotalCost string `json:"total_cost"`
		}
		_ = json.Unmarshal([]byte(body), &rep)
		return rep.TotalCost == "0.0045"
	})

	// A change made by another instance arrives by notification.
	if err := st.CreateRoute(t.Context(), &routing.Route{Name: "late", Strategy: routing.StrategyPriority, Targets: []routing.Target{{Provider: "good", Model: "up-model"}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the notified route", func() bool {
		_, body := call(t, adminKey, "GET", public+"/v1/models", "")
		return strings.Contains(body, `"late"`)
	})

	// A request that continues a client's trace, past the spent budget:
	// its usage record and its log records carry the trace ID.
	if status, body := call(t, adminKey, "DELETE", public+"/weir/v1/admin/budgets/member:root", ""); status != 204 && status != 200 {
		t.Fatalf("delete budget: %d %s", status, body)
	}
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	req, _ := http.NewRequest("POST", public+"/v1/chat/completions", strings.NewReader(`{"model":"chat","max_tokens":1,"messages":[{"role":"user","content":"traced"}]}`))
	req.Header.Set("Authorization", "Bearer "+adminKey)
	req.Header.Set("Traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("traced chat: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
	eventually(t, "the traced usage record", func() bool {
		_, body := call(t, adminKey, "GET", public+"/weir/v1/admin/usage/recent?trace_id="+traceID, "")
		return strings.Count(body, `"trace_id":"`+traceID+`"`) == 1
	})
	if !strings.Contains(log.String(), `"trace_id":"`+traceID+`"`) {
		t.Errorf("no log record of the trace:\n%s", log.String())
	}

	// An application's own key names an end user and reads what they used;
	// their ID is in the usage log alone.
	const endUser = "u-7f3c9e41"
	status, body = call(t, adminKey, "POST", public+"/weir/v1/admin/keys", `{"member":"root","end_users":true}`)
	var own struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &own); err != nil || status != 201 {
		t.Fatalf("own key: %d %s", status, body)
	}
	req, _ = http.NewRequest("POST", public+"/v1/chat/completions", strings.NewReader(`{"model":"chat","max_tokens":1,"messages":[{"role":"user","content":"ping"}]}`))
	req.Header.Set("Authorization", "Bearer "+own.Key)
	req.Header.Set("X-Weir-End-User", endUser)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("chat for an end user: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
	eventually(t, "the end user's usage", func() bool {
		_, body := call(t, own.Key, "GET", public+"/weir/v1/me/end-users/usage?end_user="+endUser, "")
		return strings.Contains(body, `"group":"`+endUser+`"`) && strings.Contains(body, `"total_requests":1`)
	})
	if got := log.String(); strings.Contains(got, endUser) || !strings.Contains(got, "end_user=*******") {
		t.Error("the log has the end user's ID, or not the masked query")
	}

	for _, path := range []string{"/livez", "/readyz"} {
		if status, body := call(t, "", "GET", internal+path, ""); status != 200 {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	// The names deploy/ queries, as the Prometheus exporter writes them.
	_, metrics := call(t, "", "GET", internal+"/metrics", "")
	if strings.Contains(metrics, endUser) {
		t.Error("the metrics have the end user's ID")
	}
	for _, name := range []string{"weir_requests_total{", "weir_upstream_errors_total{", "weir_tokens_total{", "weir_cost_usd_total{",
		"weir_request_duration_seconds_bucket{", "weir_time_to_first_byte_seconds_bucket{", "weir_probes_total{",
		"weir_credential_disables_total{", "weir_providers_disabled{", "weir_credentials_disabled{", "weir_target_ttft_seconds{",
		`http_server_request_duration_seconds_bucket{http_request_method="POST",http_response_status_code="200",http_route="/v1/chat/completions"`,
		`http_route="/weir/v1/admin/providers"`, "http_client_request_duration_seconds_bucket{",
		`tick_runs_total{`} {
		if !strings.Contains(metrics, name) {
			t.Errorf("metrics lack %s", name)
		}
	}

	// The client's transport may hold a connection it dialed for a request
	// that another connection served: the server sees it as new, and
	// http.Server.Shutdown waits five seconds for a new connection, longer
	// than the public listener's share of the shutdown budget.
	http.DefaultClient.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run: %v\n%s", err, log.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("weir did not stop")
	}
	if !strings.Contains(log.String(), "listening") {
		t.Errorf("log:\n%s", log.String())
	}
	// Another instance may take the leases at once.
	if n, err := db.Get[int](context.Background(), "SELECT count(*) FROM leases"); err != nil || n != 0 {
		t.Errorf("%d leases left, %v", n, err)
	}
}

func TestDSN(t *testing.T) {
	got, err := persistence.DSN(cask.PoolConfig{URL: "postgres://weir@db/weir", Password: "p@ss"})
	if err != nil || got != "postgres://weir:p%40ss@db/weir" {
		t.Errorf("DSN = %q, %v", got, err)
	}
	if got, _ := persistence.DSN(cask.PoolConfig{URL: "postgres://x"}); got != "postgres://x" {
		t.Errorf("DSN = %q", got)
	}
	if _, err := persistence.DSN(cask.PoolConfig{URL: "postgres://db/weir", Password: "p"}); err == nil {
		t.Error("no user accepted")
	}
}

// Admission checks current access in PostgreSQL on every request, even
// when this peer has already cached the key's secret.
func TestReplicaRevocationChecksAccessOnEveryRequest(t *testing.T) {
	dsn := dbtest.URL(t)
	secret := safe.GenerateKey()
	env := map[string]string{"WEIR_DATABASE_URL": dsn, "WEIR_SECRETS_KEY": secret, "WEIR_LISTEN": "127.0.0.1:0", "WEIR_INTERNAL_ADDRESS": "127.0.0.1:0", "WEIR_RELOAD_INTERVAL": "1h", "WEIR_GATEWAY_KEY_CACHE_TTL": "1m"}
	start := func() string {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		addr := make(chan string, 1)
		log := new(syncBuffer)
		go func() {
			done <- Run(ctx, nil, Options{Version: "test", Log: log, Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }, Started: func(a map[string]net.Addr) { addr <- "http://" + a["public"].String() }})
		}()
		select {
		case err := <-done:
			cancel()
			t.Fatalf("startup: %v %s", err, log.String())
		case a := <-addr:
			t.Cleanup(func() {
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			})
			return a
		case <-time.After(15 * time.Second):
			cancel()
			t.Fatal(log.String())
		}
		return ""
	}
	a, b := start(), start()
	db, err := cask.Open("pgx", cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, _ := safe.ParseKey(secret)
	ring, _ := safe.NewKeyring(safe.Key{ID: "1", Secret: raw})
	st := persistence.New(db, ring.WithScheme(config.Scheme))
	root := access.Member{Name: "root", Role: access.RoleAdmin}
	if err := st.CreateMember(t.Context(), &root); err != nil {
		t.Fatal(err)
	}
	issue := func(admin bool) (string, string) {
		k, r, _ := seal.GenerateAPIKey(gateway.KeyPrefix)
		if err := st.CreateKey(t.Context(), &access.Key{ID: r.ID, Hash: r.Hash, MemberID: root.ID, Admin: admin, Name: r.ID}); err != nil {
			t.Fatal(err)
		}
		return k, r.ID
	}
	operator, _ := issue(true)
	k, id := issue(false)
	status := func() int { code, _ := call(t, k, "GET", b+"/v1/models", ""); return code }
	if code := status(); code != 200 {
		t.Fatal("warm peer", code)
	}
	if code, body := call(t, operator, "PATCH", a+"/weir/v1/admin/keys/"+id, `{"revoked":true}`); code != 200 {
		t.Fatal(code, body)
	}
	if code := status(); code != 401 {
		t.Fatalf("first request after revocation returned %d", code)
	}
}

// testMCP registers an MCP server and calls its tool through weir.
func testMCP(t *testing.T, base, internal, key string, log *syncBuffer) {
	t.Helper()
	srv, err := dock.NewServer(dock.Options{Identity: dock.Static(dock.Principal{Subject: "weir"})})
	if err == nil {
		err = srv.Add(dock.NewTool("hello", dock.Spec{Input: dock.Object()}, func(context.Context, struct{}) (string, error) { return "hello from docs", nil }))
	}
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(srv)
	t.Cleanup(up.Close)
	admin := base + "/weir/v1/admin/"
	for _, c := range []struct{ method, path, body string }{
		{"POST", "apps", `{"name":"agents"}`},
		{"POST", "mcp-servers", `{"name":"docs","enabled":true,"token":"mcp-hidden","url":"` + up.URL + `/secret-path"}`},
		{"PUT", "mcp-servers/docs/grants/agents", `{"tools":["*"]}`},
	} {
		if status, body := call(t, key, c.method, admin+c.path, c.body); status >= 300 {
			t.Fatalf("%s %s: %d %s", c.method, c.path, status, body)
		}
	}
	_, body := call(t, key, "POST", admin+"keys", `{"member":"root","application":"agents","name":"agent"}`)
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, created.Key, "POST", base+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"docs__hello","arguments":{}}}`)
	if status != 200 || !strings.Contains(body, "hello from docs") {
		t.Fatalf("MCP call: %d %s", status, body)
	}
	eventually(t, "the call to be logged", func() bool {
		_, body := call(t, key, "GET", admin+"mcp-calls?outcome=ok", "")
		return strings.Contains(body, `"tool":"hello"`) && strings.Contains(body, "trace_id")
	})
	if _, body := call(t, "", "GET", internal+"/metrics", ""); !strings.Contains(body, `weir_mcp_calls_total{`) || strings.Contains(body, "secret-path") {
		t.Error("the call is not in the metrics, or the server's path is")
	}
	if _, body := call(t, key, "GET", admin+"status", ""); !strings.Contains(body, `"mcp":true`) {
		t.Errorf("status %s", body)
	}
	if strings.Contains(log.String(), "mcp-hidden") {
		t.Error("the log holds the server's token")
	}
}

func testConsoleLogin(t *testing.T, base, key string, root access.Member) {
	t.Helper()
	password := `{"password":"a test password"}`
	set := func() {
		if code, body := call(t, key, "PUT", base+"/weir/v1/admin/members/"+root.ID.String()+"/password", password); code != 204 {
			t.Fatalf("set password: %d %s", code, body)
		}
	}
	do := func(method, path, body string, cookie *http.Cookie, want int) *http.Cookie {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("X-Weir-Console", "1")
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			data, _ := io.ReadAll(res.Body)
			t.Fatalf("console %s: %d %s", path, res.StatusCode, data)
		}
		if len(res.Cookies()) > 0 {
			return res.Cookies()[0]
		}
		return nil
	}
	set()
	const login = "/weir/v1/auth/login"
	const me = "/weir/v1/me"
	const credentials = `{"name":"Root","password":"a test password","remember":true}`
	do("POST", login, `{"name":"root","password":"wrong"}`, nil, 401)
	cookie := do("POST", login, credentials, nil, 204)
	if cookie == nil || !cookie.Secure || !cookie.HttpOnly || cookie.MaxAge <= 0 || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("session cookie flags")
	}
	do("GET", me, "", cookie, 200)
	do("GET", "/weir/v1/admin/members", "", cookie, 200)
	do("GET", "/v1/models", "", cookie, 401)
	do("POST", "/weir/v1/auth/logout", "{}", cookie, 204)
	do("GET", me, "", cookie, 401)
	cookie = do("POST", login, credentials, nil, 204)
	set()
	do("GET", me, "", cookie, 401)

	// Members change their own profile and password. A profile change
	// keeps the session; a password change ends the others and starts
	// the asking one again.
	cookie = do("POST", login, credentials, nil, 204)
	other := do("POST", login, credentials, nil, 204)
	do("PATCH", me, `{"email":"root@example.com","avatar":"data:image/png;base64,iVBORw0KGgo="}`, cookie, 200)
	do("PATCH", me, `{"avatar":"javascript:alert(1)"}`, cookie, 400)
	do("PATCH", me, `{"role":"member"}`, cookie, 400)
	do("GET", me, "", cookie, 200)
	const change = "/weir/v1/me/password"
	do("PUT", change, `{"current":"wrong password","password":"another test password"}`, cookie, 400)
	do("PUT", change, `{"current":"a test password","password":"short"}`, cookie, 400)
	renewed := do("PUT", change, `{"current":"a test password","password":"another test password"}`, cookie, 204)
	if renewed == nil {
		t.Fatal("password change set no cookie")
	}
	do("GET", me, "", renewed, 200)
	do("GET", me, "", cookie, 401)
	do("GET", me, "", other, 401)
	// The old password is no longer the current one.
	do("PUT", change, `{"current":"a test password","password":"a third test password"}`, renewed, 400)
	if code, body := call(t, key, "GET", base+me, ""); code != 200 || !strings.Contains(body, `"password":true`) || !strings.Contains(body, `"avatar":"data:image/png`) {
		t.Fatalf("me: %d %s", code, body)
	}
}
