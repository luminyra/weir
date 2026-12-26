package cli

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type seen struct {
	method, path, query, auth, body string
}

// api is a fake admin API that records requests and answers with reply.
type api struct {
	mu    sync.Mutex
	reqs  []seen
	reply func(r *http.Request) (int, string)
	srv   *httptest.Server
}

func newAPI(t *testing.T) *api {
	a := &api{reply: func(*http.Request) (int, string) { return 200, `{"ok":true}` }}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.reqs = append(a.reqs, seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(body)})
		reply := a.reply
		a.mu.Unlock()
		status, out := reply(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, out)
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *api) last() seen {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reqs[len(a.reqs)-1]
}

func (a *api) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.reqs)
}

func testEnv(t *testing.T, vars map[string]string) (Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return Env{
		Lookup: func(k string) (string, bool) { v, ok := vars[k]; return v, ok },
		Stdin:  strings.NewReader(`{"from":"stdin"}`), Stdout: &out, Stderr: &errOut,
		Home: t.TempDir(), HTTP: http.DefaultClient,
	}, &out, &errOut
}

func TestAdminCommands(t *testing.T) {
	a := newAPI(t)
	env, out, _ := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL, "WEIR_KEY": "weir_k_s"})
	file := filepath.Join(t.TempDir(), "p.json")
	_ = os.WriteFile(file, []byte(`{"from":"file"}`), 0o600)
	for _, tc := range []struct {
		args               []string
		method, path, body string
	}{
		{[]string{"members"}, "GET", "/weir/v1/admin/members", ""},
		{[]string{"members", "list", "-query", "x=1"}, "GET", "/weir/v1/admin/members", ""},
		{[]string{"members", "get", "alice"}, "GET", "/weir/v1/admin/members/alice", ""},
		{[]string{"members", "create", "name=alice", "role=admin"}, "POST", "/weir/v1/admin/members", `{"name":"alice","role":"admin"}`},
		{[]string{"members", "readmit", "alice", "confirm=true"}, "POST", "/weir/v1/admin/members/alice/readmit", `{"confirm":true}`},
		{[]string{"members", "update", "alice", "disabled=true"}, "PATCH", "/weir/v1/admin/members/alice", `{"disabled":true}`},
		{[]string{"members", "delete", "alice"}, "DELETE", "/weir/v1/admin/members/alice", ""},
		{[]string{"keys", "create", "member=alice", "rpm=60", `allowed=["claude-*"]`}, "POST", "/weir/v1/admin/keys", `{"member":"alice","rpm":60,"allowed":["claude-*"]}`},
		{[]string{"keys", "revoke", "kid"}, "PATCH", "/weir/v1/admin/keys/kid", `{"revoked":true}`},
		{[]string{"providers", "create", "-data", `{"name":"a"}`}, "POST", "/weir/v1/admin/providers", `{"name":"a"}`},
		{[]string{"providers", "create", "-f", file}, "POST", "/weir/v1/admin/providers", `{"from":"file"}`},
		{[]string{"providers", "update", "a", "-f", "-"}, "PATCH", "/weir/v1/admin/providers/a", `{"from":"stdin"}`},
		{[]string{"providers", "test", "a", "-model", "m", "-credential", "k2"}, "POST", "/weir/v1/admin/providers/a/test", `{"dialect":"","model":"m","credential":"k2"}`},
		{[]string{"providers", "credentials", "a"}, "GET", "/weir/v1/admin/providers/a/credentials", ""},
		{[]string{"providers", "credentials", "a", "get", "k1"}, "GET", "/weir/v1/admin/providers/a/credentials/k1", ""},
		{[]string{"providers", "credentials", "a", "add", "label=k2", "secret=sk-2", "weight=2"}, "POST", "/weir/v1/admin/providers/a/credentials", `{"label":"k2","secret":"sk-2","weight":2}`},
		{[]string{"providers", "credentials", "a", "update", "k2", "disabled=true"}, "PATCH", "/weir/v1/admin/providers/a/credentials/k2", `{"disabled":true}`},
		{[]string{"providers", "credentials", "a", "update", "k2", "price_rate=0.5", `spend_cap={"amount":"5","window":"day"}`}, "PATCH", "/weir/v1/admin/providers/a/credentials/k2", `{"price_rate":"0.5","spend_cap":{"amount":"5","window":"day"}}`},
		{[]string{"providers", "credentials", "a", "remove", "k2"}, "DELETE", "/weir/v1/admin/providers/a/credentials/k2", ""},
		{[]string{"routes", "show", "chat"}, "GET", "/weir/v1/admin/routes/chat", ""},
		{[]string{"routes", "status", "chat"}, "GET", "/weir/v1/admin/routes/chat/status", ""},
		{[]string{"providers", "quota"}, "GET", "/weir/v1/admin/quota", ""},
		{[]string{"providers", "quota", "a"}, "GET", "/weir/v1/admin/providers/a/quota", ""},
		{[]string{"providers", "quota", "a", "refresh"}, "POST", "/weir/v1/admin/providers/a/quota/refresh", ""},
		{[]string{"alerts", "create", "name=ops", "url=https://hooks.example.com/x", "format=slack"}, "POST", "/weir/v1/admin/alerts", `{"name":"ops","url":"https://hooks.example.com/x","format":"slack"}`},
		{[]string{"alerts", "test", "ops"}, "POST", "/weir/v1/admin/alerts/ops/test", ""},
		{[]string{"alerts", "enable", "ops"}, "PATCH", "/weir/v1/admin/alerts/ops", `{"enabled":true}`},
		{[]string{"alerts", "disable", "ops"}, "PATCH", "/weir/v1/admin/alerts/ops", `{"enabled":false}`},
		{[]string{"alerts", "update", "ops", "enabled=true"}, "PATCH", "/weir/v1/admin/alerts/ops", `{"enabled":true}`},
		{[]string{"alerts"}, "GET", "/weir/v1/admin/alerts", ""},
		{[]string{"safety-policies"}, "GET", "/weir/v1/admin/safety-policies", ""},
		{[]string{"safety-policies", "create", "name=pii", `detectors={"email":"mask"}`}, "POST", "/weir/v1/admin/safety-policies", `{"name":"pii","detectors":{"email":"mask"}}`},
		{[]string{"safety-policies", "update", "pii", "disabled=true"}, "PATCH", "/weir/v1/admin/safety-policies/pii", `{"disabled":true}`},
		{[]string{"safety-policies", "test", "pii", "text=123"}, "POST", "/weir/v1/admin/safety-policies/pii/test", `{"text":"123"}`},
		{[]string{"safety-policies", "delete", "pii"}, "DELETE", "/weir/v1/admin/safety-policies/pii", ""},
		{[]string{"apps", "update", "editor", "safety_policy=null"}, "PATCH", "/weir/v1/admin/apps/editor", `{"safety_policy":null}`},
		{[]string{"mcp-servers"}, "GET", "/weir/v1/admin/mcp-servers", ""},
		{[]string{"mcp-servers", "create", "name=docs", "url=https://docs.example.com/mcp", "token=123"}, "POST", "/weir/v1/admin/mcp-servers", `{"name":"docs","url":"https://docs.example.com/mcp","token":"123"}`},
		{[]string{"mcp-servers", "enable", "docs"}, "PATCH", "/weir/v1/admin/mcp-servers/docs", `{"enabled":true}`},
		{[]string{"mcp-servers", "disable", "docs"}, "PATCH", "/weir/v1/admin/mcp-servers/docs", `{"enabled":false}`},
		{[]string{"mcp-servers", "tools", "docs"}, "GET", "/weir/v1/admin/mcp-servers/docs/tools", ""},
		{[]string{"mcp-servers", "refresh", "docs"}, "POST", "/weir/v1/admin/mcp-servers/docs/refresh", ""},
		{[]string{"mcp-servers", "grants", "docs"}, "GET", "/weir/v1/admin/mcp-servers/docs/grants", ""},
		{[]string{"mcp-servers", "grant", "docs", "editor", "search", "read"}, "PUT", "/weir/v1/admin/mcp-servers/docs/grants/editor", `{"tools":["search","read"]}`},
		{[]string{"mcp-servers", "revoke", "docs", "editor"}, "DELETE", "/weir/v1/admin/mcp-servers/docs/grants/editor", ""},
		{[]string{"mcp-servers", "delete", "docs"}, "DELETE", "/weir/v1/admin/mcp-servers/docs", ""},
		{[]string{"mcp-calls", "-query", "server=docs", "-limit", "5"}, "GET", "/weir/v1/admin/mcp-calls", ""},
		{[]string{"models", "unpriced"}, "GET", "/weir/v1/admin/models/unpriced", ""},
		{[]string{"models", "set", "gpt-x", `price={"rates":{"input_tokens":"1"}}`}, "PUT", "/weir/v1/admin/models/gpt-x", `{"price":{"rates":{"input_tokens":"1"}}}`},
		{[]string{"models"}, "GET", "/weir/v1/admin/models", ""},
		{[]string{"models", "update", "gpt-x", "context_window=400000"}, "PATCH", "/weir/v1/admin/models/gpt-x", `{"context_window":400000}`},
		{[]string{"models", "delete", "gpt-x"}, "DELETE", "/weir/v1/admin/models/gpt-x", ""},
		{[]string{"budgets", "set", "member:alice", "month=200", "5h=$20"}, "PUT", "/weir/v1/admin/budgets/member:alice", `{"limits":[{"window":"month","max":"200"},{"window":"5h","max":"20"}]}`},
		{[]string{"budgets", "set", "member:alice", "-data", `{"limits":[]}`}, "PUT", "/weir/v1/admin/budgets/member:alice", `{"limits":[]}`},
		{[]string{"budgets", "get", "member:alice"}, "GET", "/weir/v1/admin/budgets/member:alice", ""},
		{[]string{"budgets", "delete", "member:alice"}, "DELETE", "/weir/v1/admin/budgets/member:alice", ""},
		{[]string{"budgets"}, "GET", "/weir/v1/admin/budgets", ""},
		{[]string{"usage", "recent"}, "GET", "/weir/v1/admin/usage/recent", ""},
		{[]string{"usage"}, "GET", "/weir/v1/admin/usage", ""},
		{[]string{"audit"}, "GET", "/weir/v1/admin/audit", ""},
		{[]string{"status"}, "GET", "/weir/v1/admin/status", ""},
		{[]string{"catalog"}, "GET", "/weir/v1/admin/catalog", ""},
		{[]string{"catalog", "status"}, "GET", "/weir/v1/admin/catalog", ""},
		{[]string{"catalog", "sync"}, "POST", "/weir/v1/admin/catalog/sync", ""},
		{[]string{"catalog", "get", "openai/gpt-x"}, "GET", "/weir/v1/admin/catalog/models/openai/gpt-x", ""},
		{[]string{"presets"}, "GET", "/weir/v1/admin/presets", ""},
		{[]string{"presets", "models"}, "GET", "/weir/v1/admin/presets/models", ""},
		{[]string{"presets", "models", "zhipu"}, "GET", "/weir/v1/admin/presets/models", ""},
		{[]string{"presets", "routes", "glm", "glm-5.4"}, "POST", "/weir/v1/admin/presets/routes", `{"provider":"glm","models":["glm-5.4"]}`},
	} {
		if err := Admin(t.Context(), tc.args, env); err != nil {
			t.Errorf("%v: %v", tc.args, err)
			continue
		}
		got := a.last()
		if got.method != tc.method || got.path != tc.path || got.auth != "Bearer weir_k_s" {
			t.Errorf("%v: sent %s %s (%s)", tc.args, got.method, got.path, got.auth)
		}
		if tc.body != "" && !sameJSON(got.body, tc.body) {
			t.Errorf("%v: body %s, want %s", tc.args, got.body, tc.body)
		}
	}
	if err := Admin(t.Context(), []string{"usage", "recent", "-trace", "4bf92f3577b34da6a3ce929d0e0e4736"}, env); err != nil {
		t.Fatal(err)
	}
	if got := a.last(); got.path != "/weir/v1/admin/usage/recent" || got.query != "trace_id=4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("usage of a trace: %s?%s", got.path, got.query)
	}
	if !strings.Contains(out.String(), `"ok": true`) || !strings.Contains(out.String(), "deleted") {
		t.Errorf("output:\n%s", out.String())
	}

	a.reply = func(*http.Request) (int, string) { return 201, `{"key":"weir_new_key","record":{}}` }
	_, _, errOut := func() (Env, *bytes.Buffer, *bytes.Buffer) { return testEnv(t, nil) }()
	env.Stderr = errOut
	if err := Admin(t.Context(), []string{"keys", "create", "member=a"}, env); err != nil || !strings.Contains(errOut.String(), "only once") {
		t.Errorf("key create: %v %q", err, errOut.String())
	}

	a.reply = func(*http.Request) (int, string) {
		return 403, `{"title":"Forbidden","status":403,"detail":"this key may not use the admin API","message":"this key may not use the admin API"}`
	}
	err := Admin(t.Context(), []string{"members"}, env)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 403 || !strings.Contains(apiErr.Error(), "may not") {
		t.Errorf("api error: %v", err)
	}
}

func sameJSON(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x, json.Deterministic(true))
	ya, _ := json.Marshal(y, json.Deterministic(true))
	return string(xa) == string(ya)
}

func TestAdminUsageErrors(t *testing.T) {
	a := newAPI(t)
	env, _, _ := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL, "WEIR_KEY": "k"})
	for _, args := range [][]string{
		nil, {"help"}, {"planets"}, {"status", "now"}, {"members", "get"}, {"members", "update"}, {"members", "fly"},
		{"keys", "revoke"}, {"providers", "test", "a"}, {"providers", "credentials"}, {"providers", "credentials", "a", "fly"},
		{"providers", "credentials", "a", "update"}, {"models", "set"}, {"models", "delete"}, {"alerts", "test"}, {"alerts", "enable"}, {"safety-policies", "test"}, {"safety-policies", "fly"}, {"mcp-servers", "enable"}, {"mcp-servers", "tools"}, {"mcp-servers", "refresh"}, {"mcp-servers", "grants"}, {"mcp-servers", "grant", "a", "b"}, {"mcp-servers", "revoke", "a"}, {"mcp-servers", "fly"}, {"mcp-calls", "get"}, {"models", "fly"},
		{"budgets", "get"}, {"budgets", "set"}, {"budgets", "set", "member:a", "month"}, {"budgets", "fly"},
		{"members", "create", "-data", "{"}, {"members", "create", "-data", "{}", "a=b"}, {"members", "create", "novalue"},
		{"members", "create", "-f", "/no/such/file"},
		{"catalog", "get"}, {"catalog", "sync", "now"}, {"catalog", "fly"}, {"routes", "status"}, {"providers", "quota", "a", "b"},
		{"presets", "routes"}, {"presets", "models", "a", "b"}, {"presets", "fly"},
		{"members", "-trace", "4bf92f3577b34da6a3ce929d0e0e4736"},
		// Arguments and flags that a command would ignore.
		{"members", "list", "alice"}, {"members", "get", "alice", "bob"}, {"members", "delete", "alice", "bob"},
		{"usage", "fly"}, {"usage", "recent", "x"}, {"models", "unpriced", "x"}, {"keys", "revoke", "a", "b"},
		{"providers", "quota", "refresh", "a"}, {"providers", "credentials", "a", "get", "k1", "k2"},
		{"members", "get", "alice", "-limit", "5"}, {"members", "delete", "alice", "-data", "{}"}, {"members", "-model", "m"},
		{"providers", "create", "name=a", "-credential", "k"}, {"mcp-servers", "grant", "docs", "app", "*", "-data", "{}"},
		{"status", "-all"}, {"alerts", "enable", "ops", "-f", "x"}, {"budgets", "set", "member:a", "month=1", "-data", "{}"},
	} {
		n := a.count()
		if err := Admin(t.Context(), args, env); !errors.Is(err, ErrUsage) && (err == nil || !slices.Contains(args, "/no/such/file")) {
			t.Errorf("%v: %v", args, err)
		}
		if a.count() != n {
			t.Errorf("%v: sent a request", args)
		}
	}
	for want, args := range map[string][]string{
		"-limit does not apply to weir admin keys revoke":                        {"keys", "revoke", "a", "-limit", "1"},
		"weir admin providers credentials <provider> update <credential> [data]": {"providers", "credentials", "a", "update"},
		"weir admin keys revoke <id>":                                            {"keys", "revoke"},
		`unknown command "credentials fly" for providers`:                        {"providers", "credentials", "a", "fly"},
	} {
		if err := Admin(t.Context(), args, env); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
	env2, _, _ := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL})
	if err := Admin(t.Context(), []string{"members"}, env2); !errors.Is(err, ErrUsage) {
		t.Errorf("no key: %v", err)
	}
	if err := Admin(t.Context(), []string{"members", "-nope"}, env); err == nil {
		t.Error("bad flag accepted")
	}
	env3, _, _ := testEnv(t, map[string]string{"WEIR_SERVER": "http://127.0.0.1:1", "WEIR_KEY": "k"})
	if err := Admin(t.Context(), []string{"members"}, env3); err == nil {
		t.Error("unreachable server accepted")
	}
}

func TestErrorMessage(t *testing.T) {
	for body, want := range map[string]string{
		`{"message":"m1"}`:           "m1",
		`{"error":"m2"}`:             "m2",
		`{"error":{"message":"m3"}}`: "m3",
		"plain text\n":               "plain text",
		`{"error":{"code":5}}`:       `{"error":{"code":5}}`,
	} {
		if got := errorMessage([]byte(body)); got != want {
			t.Errorf("%s: %q", body, got)
		}
	}
	var b bytes.Buffer
	if err := printJSON(&b, []byte("not json")); err != nil || b.String() != "not json" {
		t.Errorf("printJSON fallback %q %v", b.String(), err)
	}
	if err := printJSON(&b, nil); err != nil {
		t.Error(err)
	}
}

func TestUsage(t *testing.T) {
	a := newAPI(t)
	a.reply = func(r *http.Request) (int, string) {
		return 200, `{"rows":[{"group":"0193","name":"alice","requests":3,"errors":1,"input_tokens":10,"output_tokens":5,"cost":"1.50"},{"group":"","requests":1,"cost":"0"}],"total_cost":"1.50","total_requests":4}`
	}
	env, out, _ := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL, "WEIR_KEY": "k"})
	env.IsTerminal = true
	if err := Usage(t.Context(), nil, env); err != nil {
		t.Fatal(err)
	}
	if got := a.last(); got.path != "/weir/v1/me/usage" {
		t.Errorf("path %s", got.path)
	}
	if s := out.String(); !strings.Contains(s, "alice") || !strings.Contains(s, "TOTAL") || !strings.Contains(s, "1.50") {
		t.Errorf("table:\n%s", s)
	}
	if err := Usage(t.Context(), []string{"-all", "-by", "model", "-from", "2026-12-01"}, env); err != nil {
		t.Fatal(err)
	}
	if got := a.last(); got.path != "/weir/v1/admin/usage" || !strings.Contains(got.query, "by=model") || !strings.Contains(got.query, "from=2026-12-01") {
		t.Errorf("admin usage %s?%s", got.path, got.query)
	}
	if err := Usage(t.Context(), []string{"-session", "s1", "-by", "route"}, env); err != nil {
		t.Fatal(err)
	}
	if got := a.last(); got.path != "/weir/v1/me/usage" || !strings.Contains(got.query, "session=s1") {
		t.Errorf("session usage %s?%s", got.path, got.query)
	}
	out.Reset()
	a.reply = func(r *http.Request) (int, string) {
		return 200, `{"rows":[{"group":"whisper-1","requests":2,"audio_seconds":95,"characters":0,"audio_tokens":0,"cost":"0.0095"}],"total_cost":"0.0095","total_requests":2}`
	}
	if err := Usage(t.Context(), []string{"-by", "model"}, env); err != nil || !strings.Contains(out.String(), "AUDIO SECONDS") || !strings.Contains(out.String(), "95") {
		t.Errorf("speech table: %v\n%s", err, out.String())
	}
	out.Reset()
	a.reply = func(r *http.Request) (int, string) {
		return 200, `{"rows":[{"group":"gpt-image","requests":2,"image_tokens":1056,"output_images":7,"cost":"0.28"}],"total_cost":"0.28","total_requests":2}`
	}
	if err := Usage(t.Context(), []string{"-by", "model"}, env); err != nil || !strings.Contains(out.String(), "IMAGES") || !strings.Contains(out.String(), "1056") || strings.Contains(out.String(), "AUDIO") {
		t.Errorf("image table: %v\n%s", err, out.String())
	}
	a.reply = func(r *http.Request) (int, string) {
		return 200, `{"rows":[{"group":"0193","name":"alice","requests":3}],"total_cost":"1.50","total_requests":4}`
	}
	out.Reset()
	if err := Usage(t.Context(), []string{"-member", "alice", "-json"}, env); err != nil || !strings.Contains(out.String(), `"total_requests": 4`) {
		t.Errorf("json: %v %s", err, out.String())
	}
	out.Reset()
	if err := Usage(t.Context(), []string{"-o", "json"}, env); err != nil || !strings.Contains(out.String(), `"total_requests": 4`) {
		t.Errorf("-o json: %v %s", err, out.String())
	}
	if err := Usage(t.Context(), []string{"-o", "yaml"}, env); !errors.Is(err, ErrUsage) {
		t.Errorf("-o yaml: %v", err)
	}
	a.reply = func(*http.Request) (int, string) { return 200, `not json` }
	if err := Usage(t.Context(), nil, env); err == nil {
		t.Error("bad body accepted")
	}
	a.reply = func(*http.Request) (int, string) { return 500, `{"message":"boom"}` }
	if err := Usage(t.Context(), nil, env); err == nil {
		t.Error("error accepted")
	}
	env2, _, _ := testEnv(t, nil)
	if err := Usage(t.Context(), nil, env2); !errors.Is(err, ErrUsage) {
		t.Errorf("no key: %v", err)
	}
	if err := Usage(t.Context(), []string{"-bogus"}, env); err == nil {
		t.Error("bad flag accepted")
	}
}

func TestUsageOfEndUsers(t *testing.T) {
	a := newAPI(t)
	a.reply = func(r *http.Request) (int, string) {
		return 200, `{"rows":[{"group":"u-1","requests":3,"cost":"1.50"}],"total_cost":"1.50","total_requests":3,"next":"c1"}`
	}
	env, out, errOut := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL, "WEIR_KEY": "k"})
	env.IsTerminal = true
	for want, args := range map[string][]string{
		"/weir/v1/me/end-users/usage?by=day":                                 {"-end-users", "-by", "day"},
		"/weir/v1/me/end-users/usage?by=model&end_user=u-1":                  {"-end-user", "u-1", "-by", "model"},
		"/weir/v1/me/end-users/usage?after=c0&by=end_user&limit=1":           {"-by", "end_user", "-limit", "1", "-after", "c0"},
		"/weir/v1/admin/usage?application=notes&by=end_user&from=2026-12-01": {"-by", "end_user", "-application", "notes", "-from", "2026-12-01"},
	} {
		if err := Usage(t.Context(), args, env); err != nil {
			t.Fatal(err)
		}
		if got := a.last(); got.path+"?"+got.query != want {
			t.Errorf("%v: %s?%s, want %s", args, got.path, got.query, want)
		}
	}
	if !strings.Contains(out.String(), "u-1") || !strings.Contains(errOut.String(), "More: -after c1") {
		t.Errorf("printed %s%s", out, errOut)
	}
}

func TestDefaultEnv(t *testing.T) {
	e := DefaultEnv()
	if e.Lookup == nil || e.HTTP == nil || e.Stdout == nil {
		t.Errorf("%+v", e)
	}
	if (Env{}).get("X") != "" {
		t.Error("nil lookup")
	}
}

func TestToolsTable(t *testing.T) {
	var out, notes strings.Builder
	env := Env{Stdout: &out, Stderr: &notes}
	if err := printTools(env, []byte(`{"tools":[{"name":"search","description":"Finds."}],"skipped":[{"name":"bad name","reason":"the name"}],"error":"no answer"}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "search") || !strings.Contains(notes.String(), "bad name: the name") || !strings.Contains(notes.String(), "no answer") {
		t.Errorf("%s\n%s", out.String(), notes.String())
	}
	notes.Reset()
	if err := printTools(env, []byte(`{"tools":[]}`)); err != nil || !strings.Contains(notes.String(), "Not read yet") {
		t.Errorf("%v %s", err, notes.String())
	}
}
