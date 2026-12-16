package personal

import (
	"bytes"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/port/cli"
)

func TestRefreshConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Occupy every worker as if it were serving a generation. Reads
		// time out in batches of four without launching a real CLI.
		s := &Server{}
		for range 9 {
			p := newPlugin("codex", "openai")
			p.slot <- struct{}{}
			s.pool.accounts = append(s.pool.accounts, &subscription{worker: p})
		}
		go s.Refresh(t.Context())
		synctest.Wait()
		if s.Refresh(t.Context()) {
			t.Fatal("concurrent refresh started")
		}
		for _, want := range []int{4, 8, 9} {
			time.Sleep(quotaReadTimeout)
			synctest.Wait()
			got := 0
			s.mu.RLock()
			for _, sub := range s.pool.accounts {
				if sub.report.Error != "" {
					got++
				}
			}
			s.mu.RUnlock()
			if got != want {
				t.Fatalf("completed reads = %d, want %d", got, want)
			}
		}
	})
}

func TestAccountPool(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test CLI")
	}
	home := setup(t)
	t.Setenv("CODEX_HOME", filepath.Join(home, "original"))
	put(t, filepath.Join(home, "codex"), `#!/bin/sh
name=${CODEX_HOME##*/}
case "$1" in
login)
 echo 'Logged in using ChatGPT' >&2
 exit ;;
app-server)
 read -r init
 echo '{"id":1,"result":{}}'
 read -r initialized
 read -r request
 case "$request" in *account/rateLimits/read*) ;; *) exit 1;; esac
 used=$(cat "$HOME/$name.used") || exit 1
 echo '{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":'"$used"',"windowDurationMins":300,"resetsAt":4102444800},"secondary":{"usedPercent":20,"windowDurationMins":10080,"resetsAt":4102444800}}}}'
 exit ;;
exec)
 echo "$name" >> "$HOME/calls"
 if test -e "$HOME/$name.limited"; then echo '{"type":"error","message":"usage limit reached"}';exit 1;fi
 echo '{"type":"item.completed","item":{"type":"agent_message","text":"'"$name"'"}}'
 echo '{"type":"turn.completed","usage":{"input_tokens":7,"output_tokens":3}}'
 ;;
esac
`)
	var out bytes.Buffer
	env := cli.Env{Home: home, Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard}
	for _, args := range [][]string{{"login", "codex:work"}, {"status", "codex:work"}, {"list"}} {
		if err := Auth(t.Context(), args, env); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(out.String(), "codex:work") {
		t.Fatal(out.String())
	}
	put(t, filepath.Join(home, "original.used"), "100")
	put(t, filepath.Join(home, "work.used"), "95")
	if err := Auth(t.Context(), []string{"usage", "codex:work"}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "5% left") || !strings.Contains(out.String(), "7d") {
		t.Fatal(out.String())
	}
	plugins := map[string]*plugin{"codex": newPlugin("codex", "openai")}
	mounted, err := pools(home, plugins, []string{"codex:default", "codex:work"})
	if err != nil {
		t.Fatal(err)
	}
	raw, key, err := seal.GenerateAPIKey("weir")
	if err != nil {
		t.Fatal(err)
	}
	s, err := build(t, key, []string{"a=codex/example"}, mounted)
	if err != nil {
		t.Fatal(err)
	}
	check(t, s, "wrong", "/v1/quotas", "", 401)
	check(t, s, raw, "/v1/quotas", "{}", 200, "codex:work", `"used":100`, `"used":95`)
	const path = "/v1/chat/completions"
	const body = `{"model":"a","messages":[{"role":"user","content":"hi"}]}`
	checkAccount(t, s, raw, "pool", path, body, 200, `"content":"work"`)
	check(t, s, raw, path, body, 400, "X-Weir-Account")
	checkAccount(t, s, raw, "codex:default", path, body, 429)
	checkAccount(t, s, raw, "codex:unknown", path, body, 400)
	put(t, filepath.Join(home, "work.used"), "100")
	s.Refresh(t.Context())
	checkAccount(t, s, raw, "pool", path, body, 429)
	// A failed poll leaves a spent account out until its reset.
	put(t, filepath.Join(home, "work.used"), "invalid")
	s.Refresh(t.Context())
	check(t, s, raw, "/v1/quotas", "", 200, "quota unavailable")
	checkAccount(t, s, raw, "pool", path, body, 429)
	put(t, filepath.Join(home, "original.used"), "10")
	put(t, filepath.Join(home, "work.used"), "95")
	put(t, filepath.Join(home, "original.limited"), "")
	s.Refresh(t.Context())
	checkAccount(t, s, raw, "pool", path, body, 200, `"content":"work"`)
	checkAccount(t, s, raw, "pool", path, body, 200, `"content":"work"`)
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || string(calls) != "work\noriginal\nwork\nwork\n" {
		t.Fatalf("account choices: %q %v", calls, err)
	}
	if os.Getenv("CODEX_HOME") != filepath.Join(home, "original") {
		t.Fatal("changed default profile")
	}
	for _, refs := range [][]string{{"codex", "codex:default"}, {"codex:../../x"}, {"codex:missing"}, {"unknown:test"}} {
		if _, err := pools(home, plugins, refs); err == nil {
			t.Fatalf("accepted %v", refs)
		}
	}
}

func TestModelAllowance(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test CLI")
	}
	home := setup(t)
	put(t, filepath.Join(home, "claude"), `#!/bin/sh
case "$CLAUDE_CONFIG_DIR" in */claude/work) ;; *) exit 1;; esac
if test "$1" = auth; then echo '{"loggedIn":true,"authMethod":"claude.ai"}';exit;fi
case "$*" in
*/usage) printf "%s" '{"result":"Current session: 74% used · resets 1am (UTC)\nCurrent week (all models): 80% used · resets 5am (UTC)\nCurrent week (Fable): 100% used · resets 5am (UTC)\n  90%  Other metrics","usage":{"input_tokens":0}}' ;;
*) echo '{"type":"result","subtype":"success","result":"hello"}' ;;
esac
`)
	if err := os.MkdirAll(filepath.Join(profilesDir(home, "claude"), "work"), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := account(home, "claude:work")
	if err != nil {
		t.Fatal(err)
	}
	raw, key, err := seal.GenerateAPIKey("weir")
	if err != nil {
		t.Fatal(err)
	}
	s, err := build(t, key, []string{"a=claude/sonnet", "b=claude/claude-fable-1"}, map[string][]*plugin{"claude": {p}})
	if err != nil {
		t.Fatal(err)
	}
	s.Refresh(t.Context())
	check(t, s, raw, "/v1/quotas", "", 200, "Fable", "claude:work", `"used":74`)
	if len(s.pool.accounts) != 1 || len(s.pool.accounts[0].report.Windows) != 3 {
		t.Fatal("expected one account with three windows")
	}
	check(t, s, raw, "/v1/chat/completions", `{"model":"a","messages":[{"role":"user","content":"hi"}]}`, 200, "hello")
	check(t, s, raw, "/v1/chat/completions", `{"model":"b","messages":[{"role":"user","content":"hi"}]}`, 429)
	a := s.pool.accounts[0].report
	for id, model := range s.pool.accounts[0].targets {
		q := a.quota(id, model)
		if spent, _ := q.Exhausted(time.Now().Add(25 * time.Hour)); spent {
			t.Fatal("renewed account still unavailable")
		}
	}
}

func TestPluginProfiles(t *testing.T) {
	home := setup(t)
	file := filepath.Join(home, "auth.mjs")
	put(t, file, `export default async () => ({auth:{
  provider:"example",loader:async()=>({}),
  methods:[{type:"api",authorize:async()=>({type:"success",key:process.env.WEIR_PROFILE??"original"})}],
  usage:async get=>({windows:[{name:"session",used:(await get()).key==="extra"?77:11,span:18000}]})
 }})`)
	var out bytes.Buffer
	env := cli.Env{Home: home, Stdout: &out, Stderr: io.Discard}
	for _, ref := range []string{file, file + ":extra"} {
		if err := Auth(t.Context(), []string{"login", ref}, env); err != nil {
			t.Fatal(err)
		}
	}
	id, p, err := inspect(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	mounted, err := pools(home, map[string]*plugin{id: p}, []string{"example:default", "example:extra"})
	if err != nil {
		t.Fatal(err)
	}
	raw, key, err := seal.GenerateAPIKey("weir")
	if err != nil {
		t.Fatal(err)
	}
	s, err := build(t, key, []string{"test=example/model"}, mounted)
	if err != nil {
		t.Fatal(err)
	}
	check(t, s, raw, "/v1/quotas", "{}", 200, "example:default", "example:extra", `"used":77`, `"used":11`)
	r := httptest.NewRequest("DELETE", "/v1/quotas", nil)
	r.Header.Set("x-api-key", raw)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 405 {
		t.Fatalf("status %d", w.Code)
	}
}
