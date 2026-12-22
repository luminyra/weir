//go:build integration

package admin_test

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dock"

	"github.com/luminyra/weir/internal/domain/mcp"
)

// A server is registered, read, granted and called through /mcp; its
// secrets are shown nowhere, and its log goes away with nothing else.
func TestMCPServers(t *testing.T) {
	object := dock.MustParseSchema(`{"type":"object"}`)
	docs, err := dock.NewServer(dock.Options{Identity: dock.Static(dock.Principal{Subject: "weir"})})
	if err == nil {
		say := func(_ context.Context, in jsontext.Value) (string, error) { return string(in), nil }
		err = docs.Add(dock.NewTool("search", dock.Spec{Description: "Finds.", Input: object}, say), dock.NewTool("delete", dock.Spec{Input: object}, say))
	}
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer hidden-token" || r.Header.Get("X-Team") != "hidden-team" {
			w.WriteHeader(403)
			return
		}
		docs.ServeHTTP(w, r)
	}))
	defer up.Close()
	h := newHarness(t)
	op := func(status int, method, path, body string) reply {
		t.Helper()
		r := h.must(status, h.call(h.admin, method, "/weir/v1/admin/"+path, body))
		if strings.Contains(r.body, "hidden") {
			t.Errorf("%s %s shows a secret: %s", method, path, r.body)
		}
		return r
	}
	op(400, "POST", "mcp-servers", `{"name":"docs","url":"http://192.0.2.1/mcp"}`) // plain HTTP
	r := op(201, "POST", "mcp-servers", `{"name":"docs","url":"https://docs.example.com/mcp","token":"hidden-token","headers":{"X-Team":"hidden-team"}}`)
	id := str(r.v, "id")
	if r.v["enabled"] != false || r.v["has_token"] != true || len(list(r.v, "header_names")) != 1 {
		t.Errorf("created %s", r.body)
	}
	op(409, "POST", "mcp-servers", `{"name":"docs","url":"https://b.example.com/mcp"}`)
	for _, bad := range []string{`{"name":"a_b","url":"https://a.example.com"}`, `{"name":"a","url":"ftp://a"}`, `{"name":"a","url":"https://a.example.com","bogus":1}`,
		`{"name":"a","url":"https://a.example.com","headers":{"Host":"x"}}`} {
		op(400, "POST", "mcp-servers", bad)
	}
	op(400, "PATCH", "mcp-servers/docs", `{"url":"https://evil.example.com/mcp"}`)
	if r = op(200, "GET", "mcp-servers/docs/tools", ""); r.v["read_at"] != nil || len(list(r.v, "tools")) != 0 {
		t.Errorf("tools %s", r.body)
	}

	// The fake only speaks plain HTTP, which the API refuses here: point
	// the row at it as an operator who allows private networks would.
	srv, err := h.st.MCPServerByName(t.Context(), "DOCS")
	if err != nil || srv.Token != "hidden-token" || srv.Headers["X-Team"] != "hidden-team" {
		t.Fatalf("%+v %v", srv, err)
	}
	srv.URL = up.URL
	if err := h.st.UpdateMCPServer(t.Context(), &srv); err != nil {
		t.Fatal(err)
	}
	r = op(200, "POST", "mcp-servers/docs/refresh", "")
	if len(list(r.v, "tools")) != 2 || r.v["protocol_version"] != "2026-07-28" || r.v["error"] != nil {
		t.Errorf("refresh %s", r.body)
	}

	appID := str(op(201, "POST", "apps", `{"name":"editor"}`).v, "id")
	key := str(op(201, "POST", "keys", `{"member":"root","application":"editor","name":"k"}`).v, "key")
	op(400, "PUT", "mcp-servers/docs/grants/editor", `{"tools":[]}`)
	op(404, "PUT", "mcp-servers/docs/grants/nobody", `{"tools":["*"]}`)
	op(404, "PUT", "mcp-servers/nothing/grants/editor", `{"tools":["*"]}`)
	op(200, "PUT", "mcp-servers/docs/grants/editor", `{"tools":["*"]}`)
	op(200, "PUT", "mcp-servers/docs/grants/editor", `{"tools":["search"]}`)
	if r = op(200, "GET", "mcp-servers/"+id+"/grants", ""); len(list(r.v, "grants")) != 1 || str(list(r.v, "grants")[0], "application_id") != appID {
		t.Errorf("grants %s", r.body)
	}
	const callSearch = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"docs__search","arguments":{"q":"private words"}}}`
	if r = h.must(200, h.call(key, "POST", "/mcp", callSearch)); !strings.Contains(r.body, "Unknown tool") {
		t.Errorf("a server that is off answers: %s", r.body)
	}
	// Turning it on takes the URL check again, so here too by the row.
	srv.Enabled = true
	if err := h.st.UpdateMCPServer(t.Context(), &srv); err != nil {
		t.Fatal(err)
	}
	op(200, "PUT", "mcp-servers/docs/grants/editor", `{"tools":["search"]}`) // reloads
	if r = h.must(200, h.call(key, "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)); !strings.Contains(r.body, `"docs__search"`) || strings.Contains(r.body, "delete") {
		t.Errorf("list %s", r.body)
	}
	if r = h.must(200, h.call(key, "POST", "/mcp", callSearch)); !strings.Contains(r.body, "private words") {
		t.Errorf("call %s", r.body)
	}

	r = op(200, "GET", "mcp-calls?server=docs&application=editor&member=root&outcome=ok", "")
	if calls := list(r.v, "calls"); len(calls) != 1 || str(calls[0], "tool") != "search" || strings.Contains(r.body, "private words") {
		t.Errorf("calls %s", r.body)
	}
	if r = op(200, "GET", "mcp-calls?limit=1", ""); str(r.v, "next") == "" || str(list(r.v, "calls")[0], "outcome") != "ok" {
		t.Errorf("calls %s", r.body)
	}
	op(404, "GET", "mcp-calls?application=nobody", "")
	if r = op(200, "GET", "keys", ""); !strings.Contains(r.body, "last_used_at") {
		t.Errorf("a key that called a tool is unused: %s", r.body)
	}
	op(204, "DELETE", "mcp-servers/docs/grants/editor", "")
	op(404, "DELETE", "mcp-servers/docs/grants/editor", "")
	op(200, "PUT", "mcp-servers/docs/grants/editor", `{"tools":["search"]}`)
	op(204, "DELETE", "mcp-servers/docs", "") // with its grants
	op(404, "GET", "mcp-servers/docs", "")
	if grants, err := h.st.MCPGrants(t.Context()); err != nil || len(grants) != 0 {
		t.Errorf("grants of a deleted server %v %v", grants, err)
	}
	if r = op(200, "GET", "audit", ""); !strings.Contains(r.body, "mcp_server") || !strings.Contains(r.body, `"grant"`) {
		t.Errorf("audit %s", r.body)
	}
	// A member's key does not reach any of it.
	op(201, "POST", "members", `{"name":"alice"}`)
	alice := str(op(201, "POST", "keys", `{"member":"alice"}`).v, "key")
	for _, path := range []string{"mcp-servers", "mcp-calls"} {
		h.must(403, h.call(alice, "GET", "/weir/v1/admin/"+path, ""))
	}
}

func TestMCPCallLog(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	old := mcp.Call{ID: uuid.NewV7(), CreatedAt: time.Now().Add(-48 * time.Hour), Tool: "a\x00b\xff", UserAgent: "x\x00", Outcome: mcp.OutcomeOK}
	recent := mcp.Call{ID: uuid.NewV7(), CreatedAt: time.Now(), Tool: "c", Outcome: mcp.OutcomeOK, Arguments: jsontext.Value(`{"n":9007199254740993}`)}
	if err := h.st.InsertMCPCalls(ctx, []mcp.Call{old, recent}); err != nil {
		t.Fatal(err)
	}
	if n, err := h.st.SweepMCPCalls(ctx, time.Now().Add(-24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("swept %d %v", n, err)
	}
	r := h.must(200, h.call(h.admin, "GET", "/weir/v1/admin/mcp-calls", ""))
	if len(list(r.v, "calls")) != 1 || !strings.Contains(r.body, `{"n":9007199254740993}`) {
		t.Errorf("calls %s", r.body)
	}
}
