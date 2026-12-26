package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/port/cli"
)

func testEnv(t *testing.T, vars map[string]string) (cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return cli.Env{
		Lookup: func(k string) (string, bool) { v, ok := vars[k]; return v, ok },
		Stdin:  strings.NewReader(""), Stdout: &out, Stderr: &errOut, Home: t.TempDir(), HTTP: http.DefaultClient,
	}, &out, &errOut
}

func TestCommands(t *testing.T) {
	env, out, _ := testEnv(t, nil)
	if err := run(t.Context(), []string{"version"}, env); err != nil || strings.TrimSpace(out.String()) == "" {
		t.Errorf("version: %v %q", err, out.String())
	}
	out.Reset()
	if err := run(t.Context(), []string{"keygen"}, env); err != nil {
		t.Fatal(err)
	}
	if _, err := safe.ParseKey(out.String()); err != nil {
		t.Errorf("keygen printed %q: %v", out.String(), err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"help"}, env); err != nil || !strings.Contains(out.String(), "connect") {
		t.Errorf("help: %v", err)
	}
	if err := run(t.Context(), []string{"fly"}, env); err == nil {
		t.Error("unknown command accepted")
	}
	if err := run(t.Context(), []string{"admin"}, env); err == nil {
		t.Error("admin without a resource accepted")
	}
	if err := run(t.Context(), []string{"usage"}, env); err == nil {
		t.Error("usage without a key accepted")
	}
	if err := run(t.Context(), []string{"connect", "codex", "-file", t.TempDir() + "/c.toml"}, env); err != nil {
		t.Errorf("connect: %v", err)
	}
	// Commands that read the configuration need a database URL.
	for _, args := range [][]string{{"migrate"}, {"admin", "bootstrap"}, {"serve"}, {"-config", "/no/such/file"}} {
		if err := run(t.Context(), args, env); err == nil {
			t.Errorf("%v without configuration accepted", args)
		}
	}
	if err := run(t.Context(), []string{"migrate", "-h"}, env); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("migrate -h: %v", err)
	}
	if err := run(t.Context(), []string{"admin", "bootstrap", "-bogus"}, env); err == nil {
		t.Error("bad flag accepted")
	}
}

func TestCheck(t *testing.T) {
	valid := map[string]string{"WEIR_DATABASE_URL": "postgres://weir:hunter2@127.0.0.1:1/weir", "WEIR_SECRETS_KEY": safe.GenerateKey()}
	ward := map[string]string{"WEIR_WARD_ISSUER": "https://ward.test", "WEIR_WARD_APPS": "weir"}
	for name, tc := range map[string]struct {
		vars map[string]string
		want string // in the error; empty when the configuration is right
	}{
		"valid":              {nil, ""},
		"collector":          {map[string]string{"WEIR_TELEMETRY_OTLP_ENDPOINT": "collector:4317"}, ""},
		"collector over URL": {map[string]string{"WEIR_TELEMETRY_OTLP_ENDPOINT": "http://user:hunter2@collector:4317"}, "telemetry.otlp_endpoint"},
		"NATS":               {map[string]string{"WEIR_WARD_EVENTS_URL": "nats://weir:hunter2@nats:4222"}, ""},
		"NATS host":          {map[string]string{"WEIR_WARD_EVENTS_URL": "hunter2"}, "ward.events.url"},
		"no database":        {map[string]string{"WEIR_DATABASE_URL": ""}, "database"},
		"no key":             {map[string]string{"WEIR_SECRETS_KEY": ""}, "secrets.key"},
		"no key file":        {map[string]string{"WEIR_SECRETS_KEY": "", "WEIR_SECRETS_KEY_FILE": "/no/such/file"}, "/no/such/file"},
	} {
		vars := maps.Clone(valid)
		maps.Copy(vars, ward)
		maps.Copy(vars, tc.vars)
		maps.DeleteFunc(vars, func(_, v string) bool { return v == "" })
		env, out, errOut := testEnv(t, vars)
		err := run(t.Context(), []string{"check"}, env)
		switch {
		case tc.want == "" && (err != nil || out.String() != "configuration ok\n"):
			t.Errorf("%s: %v %q", name, err, out)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want one about %s", name, err, tc.want)
		}
		if strings.Contains(fmt.Sprint(err, out, errOut), "hunter2") {
			t.Errorf("%s shows a secret: %v %q %q", name, err, out, errOut)
		}
	}
	env, _, _ := testEnv(t, nil)
	if err := run(t.Context(), []string{"check", "-h"}, env); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("check -h: %v", err)
	}
}

// weir check has a key that only reads pass, and no other, names the app of one
// that is wrong, and does not take a ward that is away for a wrong key.
func TestCheckAsksWardAboutItsKeys(t *testing.T) {
	ward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer rk_shop":
			_, _ = io.WriteString(w, `{"appId":"shop","readOnly":true}`)
		case "Bearer rk_blog":
			_, _ = io.WriteString(w, `{"appId":"blog","readOnly":true}`)
		case "Bearer rk_full":
			_, _ = io.WriteString(w, `{"appId":"shop"}`)
		case "Bearer rk_ill":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer ward.Close()
	const away = "http://127.0.0.1:1"
	for _, tc := range []struct{ at, key, want string }{
		{ward.URL, "rk_shop", ""},
		{away, "", ""}, // without a key ward is not asked.
		{ward.URL, "rk_blog", `"shop"`},
		{ward.URL, "rk_made_up", `"shop"`},
		{ward.URL, "rk_full", `"shop"`},
		{ward.URL, "rk_ill", "is not known"},
		{away, "rk_shop", "is not known"},
	} {
		vars := map[string]string{"WEIR_DATABASE_URL": "postgres://127.0.0.1:1/weir", "WEIR_SECRETS_KEY": safe.GenerateKey(), "WEIR_WARD_ISSUER": tc.at, "WEIR_WARD_APPS": "blog,shop"}
		if tc.key != "" {
			vars["WEIR_WARD_ADDRESS"] = "127.0.0.1:1"
			vars["WEIR_CONFIG"] = writeFile(t, "[ward.secret_keys]\nblog = \"rk_blog\"\nshop = \""+tc.key+"\"\n")
		}
		env, out, errOut := testEnv(t, vars)
		err := run(t.Context(), []string{"check"}, env)
		if tc.want == "" {
			if err != nil || out.String() != "configuration ok\n" {
				t.Errorf("%q at %s: %v %q", tc.key, tc.at, err, out)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(out.String(), "ok") {
			t.Errorf("%q at %s: %v %q, want %s", tc.key, tc.at, err, out, tc.want)
		}
		if strings.Contains(fmt.Sprint(err, out, errOut), tc.key) {
			t.Errorf("shows the key: %v %q %q", err, out, errOut)
		}
	}
}

func TestExampleConfig(t *testing.T) {
	cfg, err := config.Load([]string{"-config", "../../examples/weir.toml"}, func(string) (string, bool) { return "", false }, io.Discard)
	if err != nil || cfg.Listen != ":8080" || cfg.Secrets.KeyFile == "" {
		t.Errorf("%+v %v", cfg, err)
	}
}

// writeFile returns the path of a file with content.
func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "weir.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
