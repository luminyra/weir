package weir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/port/cli"
)

// TestPersonal runs personal mode as weir personal does: the probes, the
// pool's control API and the private admin API on one loopback listener.
func TestPersonal(t *testing.T) {
	node, err := exec.Command("node", "-p", "Number(process.versions.node.split('.')[0])>=22 ? 'ok' : ''").Output()
	if err != nil || len(bytes.TrimSpace(node)) == 0 {
		t.Skip("requires Node 22+")
	}
	home := t.TempDir()
	dsn := dbtest.URL(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	env := cli.Env{Home: home, Stderr: w, Lookup: func(k string) (string, bool) {
		if k == "WEIR_DATABASE_URL" {
			return dsn, true
		}
		return "", false
	}}
	done := make(chan error, 1)
	go func() { done <- Personal(ctx, []string{"-port", "0", "-quota-refresh", "0"}, env); w.Close() }()
	// The banner names the API, then the console link with the control
	// token in its fragment.
	var banner []byte
	buf := make([]byte, 4096)
	for !bytes.Contains(banner, []byte("#key=")) {
		n, err := r.Read(buf)
		if err != nil {
			t.Fatalf("start: %v %s", err, banner)
		}
		banner = append(banner, buf[:n]...)
	}
	if !strings.Contains(string(banner), "http://127.0.0.1:") {
		t.Fatalf("start: %s", banner)
	}
	base := strings.TrimSuffix(strings.Fields(string(banner))[2], "/v1")
	_, port, _ := strings.Cut(strings.TrimPrefix(base, "http://"), ":")
	key := readSecret(t, filepath.Join(home, ".weir", "personal.key"))
	token := readSecret(t, filepath.Join(home, ".weir", fmt.Sprintf("control-%s.key", port)))

	client := http.Client{Timeout: 3 * time.Second}
	call := func(method, path, bearer, body string, status int, wants ...string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s %s: %s %q %v", method, path, resp.Status, got, err)
		}
		for _, want := range wants {
			if !strings.Contains(string(got), want) {
				t.Errorf("%s %s: missing %q in %s", method, path, want, got)
			}
		}
	}
	call("GET", "/livez", "", "", 200, "ok")
	call("GET", "/readyz", "", "", 200, "ok")
	call("GET", "/personal/accounts", key, "", 401)
	call("GET", "/personal/accounts", token, "", 200, "claude:default", "codex:default")
	call("GET", "/v1/models", token, "", 401)
	call("GET", "/v1/models", key, "", 200, "claude")
	// The admin API takes the control token and only the private
	// workspace's resources.
	call("GET", "/weir/v1/admin/apps", key, "", 401)
	call("POST", "/weir/v1/admin/apps", token, `{"name":"editor","allowed":["claude"]}`, 201)
	call("POST", "/weir/v1/admin/keys", token, `{"application":"editor","name":"dev"}`, 201, `"key":"weir_`)
	call("GET", "/weir/v1/admin/providers", token, "", 404)
	call("GET", "/weir/v1/me", key, "", 200, `"name":"local"`)
	// The console reads the quotas through the control API.
	call("GET", "/personal/quotas", key, "", 401)
	call("GET", "/personal/quotas", token, "", 200, `"account":"claude:default"`)
	call("GET", "/console/config.json", "", "", 200, `"mode":"personal"`)
	call("GET", "/console/", "", "", 200, `<div id="root">`)
	if !strings.Contains(string(banner), "/console/#key="+token) {
		t.Errorf("banner without the console link: %s", banner)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".weir", fmt.Sprintf("control-%s.key", port))); !errors.Is(err, os.ErrNotExist) {
		t.Error("control token left behind")
	}

	env.Stderr = io.Discard
	for _, spec := range []string{"missing", "invalid=other/x", "test=claude/-p"} {
		if err := Personal(t.Context(), []string{"-model", spec}, env); err == nil {
			t.Errorf("accepted invalid model %q", spec)
		}
	}
}

// TestPersonalFlags checks the arguments before anything starts.
func TestPersonalFlags(t *testing.T) {
	env := cli.Env{Home: t.TempDir(), Stderr: io.Discard}
	if err := Personal(t.Context(), []string{"-h"}, env); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-quota-refresh", "30s"}, {"extra"}, {"-unknown"}} {
		if err := Personal(t.Context(), args, env); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	env.Home = ""
	if err := Personal(t.Context(), nil, env); !errors.Is(err, cli.ErrUsage) {
		t.Errorf("no home: %v", err)
	}
}

func readSecret(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}
