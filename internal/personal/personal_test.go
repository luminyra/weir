package personal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/port/cli"
)

func setup(t *testing.T) string {
	t.Helper()
	node, err := exec.Command("node", "-p", "Number(process.versions.node.split('.')[0])>=22 ? process.execPath : ''").Output()
	if err != nil || len(bytes.TrimSpace(node)) == 0 {
		t.Skip("requires Node 22+")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+string(os.PathListSeparator)+filepath.Dir(strings.TrimSpace(string(node)))+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WEIR_SECRETS_KEY", "must-not-reach-plugins")
	return home
}

func put(t *testing.T, path, source string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
}

func gatewayFor(t *testing.T, plugins map[string]*plugin, models ...string) (http.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.key")
	first, err := keyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	record, err := keyFile(path)
	if err != nil || record.ID != first.ID || record.Hash != first.Hash {
		t.Fatalf("key restart: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mounted, err := pools(t.TempDir(), plugins, nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := build(record, models, mounted)
	if err != nil {
		t.Fatal(err)
	}
	return g, strings.TrimSpace(string(raw))
}

func check(t *testing.T, g http.Handler, key, path, body string, status int, wants ...string) {
	t.Helper()
	checkAccount(t, g, key, "", path, body, status, wants...)
}
func checkAccount(t *testing.T, g http.Handler, key, account, path, body string, status int, wants ...string) {
	t.Helper()
	method := "POST"
	if body == "" {
		method = "GET"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	if account != "" {
		r.Header.Set("X-Weir-Account", account)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: status %d: %s", path, w.Code, w.Body)
	}
	for _, want := range wants {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s missing %q in %s", path, want, w.Body)
		}
	}
}

func TestPersonal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test CLIs")
	}
	home := setup(t)
	put(t, filepath.Join(home, "codex"), `#!/bin/sh
if [ "$1" = login ]; then echo 'Logged in using ChatGPT' >&2; exit; fi
case "$*" in *--ignore-user-config*--sandbox*read-only*--model*example*) ;; *) exit 1;; esac
read -r prompt || :
case "$*" in
*--output-schema*) echo '{"type":"item.completed","item":{"type":"agent_message","text":"{\\"content\\":\\"\\",\\"calls\\":[{\\"name\\":\\"ping\\",\\"arguments\\":\\"{}\\"}]}"}}' ;;
*) echo '{"type":"item.completed","item":{"type":"agent_message","text":"hello"}}' ;;
esac
echo '{"type":"turn.completed","usage":{"input_tokens":7,"output_tokens":3}}'
`)
	put(t, filepath.Join(home, "claude"), `#!/bin/sh
if [ "$1" = auth ]; then echo '{"loggedIn":true,"authMethod":"claude.ai"}'; exit; fi
case "$*" in *--restricted*--tools*--strict-mcp-config*) ;; *) exit 1;; esac
echo '{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"hey"}}}'
echo '{"type":"result","subtype":"success","result":"hey","usage":{"input_tokens":8,"output_tokens":1}}'
`)
	plugins := map[string]*plugin{"codex": newPlugin("codex", "openai"), "claude": newPlugin("claude", "openai")}
	g, key := gatewayFor(t, plugins, "a=codex/example", "b=claude/sonnet")
	check(t, g, "bad", "/v1/models", "", 401)
	check(t, g, key, "/v1/models", "", 200, `"id":"a"`, `"id":"b"`)
	check(t, g, key, "/v1/responses", `{"model":"a","input":"hi"}`, 200, `"text":"hello"`, `"input_tokens":7`)
	check(t, g, key, "/v1/messages", `{"model":"b","max_tokens":20,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, 200, "event: message_stop", `"text":"hey"`)
	check(t, g, key, "/v1/chat/completions", `{"model":"a","messages":[{"role":"user","content":"call ping"}],"tools":[{"type":"function","function":{"name":"ping"}}]}`, 200, `"name":"ping"`, `"finish_reason":"tool_calls"`)
	check(t, g, key, "/v1/chat/completions", `{"model":"b","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"file:///ignored"}}]}]}`, 400)
	check(t, g, key, "/v1beta/models/b:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, 200, `"text":"hey"`)
	put(t, filepath.Join(home, "codex"), "#!/bin/sh\necho 'Logged in using an API key'\n")
	check(t, g, key, "/v1/chat/completions", `{"model":"a","messages":[{"role":"user","content":"hi"}]}`, 503, "weir auth login codex")
}

func TestOpenCode(t *testing.T) {
	home := setup(t)
	file := filepath.Join(home, "test.mjs")
	put(t, file, `export const Example = async ({client}) => ({
 config: async cfg=>{cfg.provider.example={npm:"@ai-sdk/openai-compatible",options:{baseURL:"https://example.invalid/v1"}}},
 auth:{
   provider:"example",
   methods:[{type:"oauth",label:"login",authorize:async()=>({method:"auto",url:"https://example.invalid",callback:async()=>({type:"success",access:"expired",refresh:"test",expires:0})})}],
   refresh:async a=>({access:"fresh",expires:Date.now()+600000}),
   loader:async getAuth=>({fetch:async (input,init)=>{
     const account=await getAuth()
     if (process.env.WEIR_SECRETS_KEY || init.headers.has("authorization") || account.access!=="fresh" || JSON.parse(init.body).model!=="x" || input!=="https://example.invalid/v1/chat/completions") throw Error("bad request")
     await client.auth.set({path:{id:"example"},body:{...account,refresh:"rotated"}})
     return Response.json({id:"test",model:"x",object:"chat.completion",choices:[{index:0,message:{role:"assistant",content:"ready"},finish_reason:"stop"}]})
   }})
 }
})`)
	id, p, err := inspect(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	env := cli.Env{Home: home, Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard}
	if err := Auth(t.Context(), []string{"login", file}, env); err != nil {
		t.Fatal(err)
	}
	g, key := gatewayFor(t, map[string]*plugin{id: p}, "local=example/x")
	check(t, g, key, "/v1/chat/completions", `{"model":"local","messages":[{"role":"user","content":"hi"}]}`, 200, "ready")
	path := filepath.Join(home, ".weir", "plugins", "example.json")
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(b, []byte("rotated")) {
		t.Fatalf("auth update failed: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("plugin auth file is not private")
	}
}

func TestPersonalServer(t *testing.T) {
	home := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	dsn := dbtest.URL(t)
	env := cli.Env{Home: home, Stderr: w, Lookup: func(k string) (string, bool) {
		if k == "WEIR_DATABASE_URL" {
			return dsn, true
		}
		return "", false
	}}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, []string{"-port", "0", "-quota-refresh", "0"}, env); w.Close() }()
	buf := make([]byte, 4096)
	n, err := r.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "http://127.0.0.1:") {
		t.Fatalf("start: %v %s", err, buf[:n])
	}
	base := strings.TrimSuffix(strings.Fields(string(buf[:n]))[2], "/v1")
	client := http.Client{Timeout: 3 * time.Second}
	for _, path := range []string{"/livez", "/readyz"} {
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Errorf("%s: %s %q %v", path, resp.Status, body, err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	env.Stderr = io.Discard
	for _, spec := range []string{"missing", "invalid=other/x", "test=claude/-p"} {
		if err := Serve(t.Context(), []string{"-model", spec}, env); err == nil {
			t.Errorf("accepted invalid model %q", spec)
		}
	}
}
