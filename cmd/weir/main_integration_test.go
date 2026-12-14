//go:build integration

package main

import (
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
)

func TestMigrateAndBootstrap(t *testing.T) {
	vars := map[string]string{"WEIR_DATABASE_URL": dbtest.URL(t), "WEIR_MIGRATE": "false"}
	env, out, _ := testEnv(t, vars)
	if err := run(t.Context(), []string{"migrate"}, env); err != nil || !strings.Contains(out.String(), "up to date") {
		t.Fatalf("migrate: %v %s", err, out.String())
	}
	if err := run(t.Context(), []string{"migrate"}, env); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"admin", "bootstrap", "-name", "ops", "-email", "ops@example.com"}, env); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, `"ops"`) || !strings.Contains(s, "weir_") {
		t.Errorf("bootstrap output %q", s)
	}
	if err := run(t.Context(), []string{"admin", "bootstrap"}, env); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("second bootstrap: %v", err)
	}
}
