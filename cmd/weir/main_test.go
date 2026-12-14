package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/port/cli"
	"github.com/luminyra/weir/internal/secret"
	"github.com/luminyra/weir/internal/weir"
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
	if _, err := secret.ParseKey(out.String()); err != nil {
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
	if version() == "" {
		t.Error("no version")
	}
}

func TestExampleConfig(t *testing.T) {
	cfg, err := weir.Load([]string{"-config", "../../examples/weir.yaml"}, func(string) (string, bool) { return "", false }, io.Discard)
	if err != nil || cfg.Listen != ":8080" || cfg.Secrets.KeyFile == "" {
		t.Errorf("%+v %v", cfg, err)
	}
}
