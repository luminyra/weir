package personal

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/seal"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/pool"
	"github.com/luminyra/weir/internal/port/cli"
)

func TestLivePool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test CLI")
	}
	_, st := dbtest.Store(t)
	home := setup(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "original"))
	put(t, filepath.Join(home, "claude"), `#!/bin/sh
if test "$1" = auth; then
  case "$CLAUDE_CONFIG_DIR" in */bad) exit 1;; esac
  echo '{"loggedIn":true,"authMethod":"claude.ai"}'
  exit
fi
case "$*" in
*/usage) printf '%s' '{"result":"Current session: 46% used · resets 1am (UTC)"}';exit;;
esac
if test "${CLAUDE_CONFIG_DIR##*/}" = original; then
 echo '{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"first"}}}'
 while ! test -e "$HOME/continue"; do sleep 0.05; done
 echo '{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"last"}}}'
fi
echo '{"type":"result","subtype":"success","result":"new-account"}'
`)
	for _, name := range []string{"work", "bad"} {
		if err := os.MkdirAll(filepath.Join(profilesDir(home, "claude"), name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	raw, key, err := seal.GenerateAPIKey("weir")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".weir"), 0700); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(nil)
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	open := func() *manager {
		plugins := map[string]*plugin{"claude": newPlugin("claude", "openai"), "codex": newPlugin("codex", "openai")}
		m, err := openManager(t.Context(), startup{st: st}, home, port, key, []string{"a=claude/sonnet", "b=codex/default"}, plugins, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.close)
		return m
	}
	m := open()
	ts.Config.Handler = m
	ts.Start()
	defer ts.Close()
	defer put(t, filepath.Join(home, "continue"), "")
	run := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if args[0] != "models" || len(args) == 1 {
			args = append(args, "-port", fmt.Sprint(port))
		}
		err := Auth(t.Context(), args, cli.Env{Home: home, Stdout: &out, Stderr: io.Discard})
		if want == "error" {
			if err == nil {
				t.Fatalf("%v unexpectedly succeeded", args)
			}
			return
		}
		if err != nil || strings.TrimSpace(out.String()) != want {
			t.Fatalf("%v: %v, %q, want %q", args, err, out.String(), want)
		}
	}
	const both = "claude:default\ncodex:default"
	run(both, "mounted")
	run("a=claude/sonnet\nb=codex/default", "models")
	run("a=claude/haiku\nb=codex/default", "models", "-port", fmt.Sprint(port), "a=claude/haiku", "b=codex/default")
	run("a=claude/sonnet\nb=codex/default", "models", "-port", fmt.Sprint(port), "a=claude/sonnet", "b=codex/default")
	check(t, m, raw, modelsPath, "", 401)
	run("error", "add", "claude:bad")
	run("error", "add", "claude:missing")
	run("error", "add", "claude:../missing")
	run("error", "add", "unconfigured:default")
	run(both, "mounted")
	check(t, m, raw, controlPath, "", 401)
	req := httptest.NewRequest("DELETE", controlPath+"/claude:default", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	rr := httptest.NewRecorder()
	m.ServeHTTP(rr, req)
	if rr.Code != 401 {
		t.Fatal("inference key authorized account change")
	}
	const path = "/v1/chat/completions"
	const body = `{"model":"a","messages":[{"role":"user","content":"hi"}]}`
	req, err = http.NewRequestWithContext(t.Context(), "POST", ts.URL+path, strings.NewReader(`{"model":"a","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", "application/json")
	client := ts.Client()
	client.Timeout = 15 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	stream := bufio.NewReader(resp.Body)
	first, err := stream.ReadString('\n')
	if err != nil || !strings.Contains(first, "first") {
		t.Fatalf("first delta %q %v", first, err)
	}
	const all = "claude:default\nclaude:work\ncodex:default"
	run(all, "add", "claude:work")
	run(all, "add", "claude:work")
	run("claude:work\ncodex:default", "remove", "claude:default")
	run("claude:work\ncodex:default", "remove", "claude:default")
	check(t, m, raw, "/v1/quotas", "", 200, "claude:work", `"used":46`)
	check(t, m, raw, path, body, 200, "new-account")
	put(t, filepath.Join(home, "continue"), "")
	tail, err := io.ReadAll(stream)
	if err != nil || !bytes.Contains(tail, []byte("last")) || !bytes.Contains(tail, []byte("[DONE]")) {
		t.Fatalf("broken stream %q %v", tail, err)
	}
	for _, file := range []string{m.tokenFile} {
		if st, e := os.Stat(file); e != nil || st.Mode().Perm() != 0600 {
			t.Fatal("not private", file)
		}
	}
	// Force a stale writer. A failed transaction must leave the published pool intact.
	m.state.Revision--
	run("error", "remove", "claude:work")
	run("claude:work\ncodex:default", "mounted")
	m.state.Revision++
	run("codex:default", "remove", "claude:work")
	if _, ok := m.State().Route("a", false); ok {
		t.Fatal("route left with no accounts")
	}
	run("No accounts mounted.", "remove", "codex:default")
	check(t, m, raw, "/v1/models", "", 200, `"data":[]`)
	ts.Close()
	m.close()
	if _, err := os.Stat(m.tokenFile); !os.IsNotExist(err) {
		t.Fatal("control token left behind")
	}
	port++
	empty := open()
	if len(empty.names()) != 0 {
		t.Fatal("default accounts resurrected")
	}
	if err := empty.change(t.Context(), "claude:work", true); err != nil {
		t.Fatal(err)
	}
	check(t, empty, raw, path, body, 200, "new-account")
	restored := open()
	if !slices.Equal(restored.names(), []string{"claude:work"}) {
		t.Fatal(restored.names())
	}
	check(t, restored, raw, "/v1/quotas", "", 200, `"used":46`)
	if _, err := st.PrivatePools(t.Context(), access.Key{ID: key.ID}); err == nil {
		t.Fatal("accepted another owner")
	}
	if _, err := openManager(t.Context(), startup{st: st, seed: pool.Selection{"claude": {"default"}}}, home, port, key, nil, restored.plugins, false); err == nil {
		t.Fatal("startup override accepted")
	}
	if err := st.ClaimWorkspace(t.Context(), "team"); err == nil {
		t.Fatal("team can open private schema")
	}
	if _, err := os.Stat(filepath.Join(home, ".weir", fmt.Sprintf("pool-%d.json", port-1))); !os.IsNotExist(err) {
		t.Fatal("unexpected pool file")
	}
}
func TestLivePluginPool(t *testing.T) {
	_, st := dbtest.Store(t)
	home := setup(t)
	file := filepath.Join(home, "test.mjs")
	put(t, file, `export default async()=>({auth:{provider:"example",loader:async()=>({}),
 methods:[{type:"api",authorize:async()=>({type:"success",key:"example-key"})}],
 usage:async()=>({windows:[{name:"5h",used:10}]})}})`)
	env := cli.Env{Home: home, Stdout: io.Discard, Stderr: io.Discard}
	if err := Auth(t.Context(), []string{"login", file + ":second"}, env); err != nil {
		t.Fatal(err)
	}
	id, p, err := inspect(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	raw, key, err := seal.GenerateAPIKey("weir")
	if err != nil {
		t.Fatal(err)
	}
	m, err := openManager(t.Context(), startup{st: st}, home, 8787, key, []string{"demo=example/x"}, map[string]*plugin{id: p}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer m.close()
	if err := m.change(t.Context(), "example:missing", true); err == nil {
		t.Fatal("missing plugin profile accepted")
	}
	if err := m.change(t.Context(), "example:second", true); err != nil {
		t.Fatal(err)
	}
	check(t, m, raw, "/v1/quotas", "", 200, "example:second", `"used":10`)
	if err := m.change(t.Context(), "example:second", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".weir", "plugins", "example.second.json")); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateImportAndControl(t *testing.T) {
	_, st := dbtest.Store(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".weir")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "pool-8787.json")
	put(t, file, `{"codex":[],"claude":["default","missing"]}`)
	seed, err := seedSelection(nil, file)
	if err != nil {
		t.Fatal(err)
	}
	raw, key, _ := seal.GenerateAPIKey("weir")
	plugins := map[string]*plugin{"claude": newPlugin("claude", "openai"), "codex": newPlugin("codex", "openai")}
	var out bytes.Buffer
	b := startup{st: st, seed: seed, preview: &out}
	if _, err := openManager(t.Context(), b, home, 8787, key, nil, plugins, false); err != nil || !strings.Contains(out.String(), `"needs_login":["claude:missing"]`) {
		t.Fatal(err, out.String())
	}
	if plan, err := st.PrivatePools(t.Context(), access.Key{}); err != nil || plan.Revision != 0 {
		t.Fatal("preview wrote a pool")
	}
	b.preview = nil
	m, err := openManager(t.Context(), b, home, 8787, key, nil, plugins, false)
	if err != nil {
		t.Fatal(err)
	}
	initial := m.state.Revision
	m.close()
	m, err = openManager(t.Context(), b, home, 8999, key, nil, plugins, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.close()
	if m.state.Revision != initial || !slices.Equal(m.names(), []string{"claude:default"}) {
		t.Fatal("reimport changed pool")
	}
	check(t, m, raw, "/weir/v1/admin/apps", "", 401)
	check(t, m, m.token, "/weir/v1/admin/apps", `{"name":"editor","allowed":["claude"]}`, 201)
	check(t, m, m.token, "/weir/v1/admin/keys", `{"application":"editor","name":"dev"}`, 201, `"key":"weir_`)
	check(t, m, m.token, "/weir/v1/admin/providers", "", 404)
	check(t, m, m.token, "/v1/models", "", 401)
	check(t, m, raw, "/v1/models", "", 200, "claude")
	check(t, m, raw, "/weir/v1/me", "", 200, `"name":"local"`)
	if err := m.setModels(t.Context(), []string{"x=claude/sonnet", "y=claude/haiku"}); err != nil {
		t.Fatal(err)
	}
	check(t, m, raw, "/v1/models", "", 200, `"id":"x"`, `"id":"y"`)
	if err := m.setModels(t.Context(), []string{"bad=codex/default"}); err == nil {
		t.Fatal("removed mounted provider")
	}
	saved, err := st.PrivatePools(t.Context(), access.Key{ID: key.ID, Hash: key.Hash})
	if err != nil || !slices.Equal(saved.Models, m.models) || len(saved.Members) != 1 {
		t.Fatal("aliases not persisted", saved, err)
	}
	if err := m.setModels(t.Context(), []string{"x=claude/sonnet", "b=codex/default"}); err != nil {
		t.Fatal(err)
	}
	if len(m.mounted["codex"]) != 0 {
		t.Fatal("new provider gained implicit login")
	}
	if lock, err := st.LockExecutor(t.Context()); err != nil {
		t.Fatal(err)
	} else {
		defer lock.Close()
		if other, err := st.LockExecutor(t.Context()); err == nil {
			other.Close()
			t.Fatal("two executors acquired")
		}
	}
}
