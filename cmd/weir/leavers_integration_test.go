//go:build integration

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
)

// wardOf answers as ward's HTTP side does: key is of app, and only here is
// still there.
func wardOf(t *testing.T, app, key, here string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("client_id") != app || r.PostFormValue("client_secret") != key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		}
	})
	mux.HandleFunc("GET /v1/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != here {
			w.WriteHeader(http.StatusNotFound)
			reason := map[string]string{"users": "USER_NOT_FOUND", "machines": "MACHINE_NOT_FOUND"}[r.PathValue("kind")]
			_, _ = fmt.Fprintf(w, `{"details":[{"reason":%q,"domain":"ward.luminyra.dev"}]}`, reason)
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// ward deleted a user and a machine without weir hearing of it, and an
// operator turns their members off.
func TestDeleteUsers(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("0193c3b0-0000-7000-8000-%012d", n) }
	here, gone, agent, off := id(1), id(2), "machine_"+id(3), id(4)
	ward := wardOf(t, "tools", "sk_1", here)
	url := dbtest.URL(t)
	env, out, _ := testEnv(t, map[string]string{
		"WEIR_DATABASE_URL": url, "WEIR_SECRETS_KEY": safe.GenerateKey(), "WEIR_WARD_ISSUER": ward.URL, "WEIR_WARD_APPS": "tools,other",
		"WEIR_WARD_ADDRESS": "127.0.0.1:1", "WEIR_WARD_INSECURE": "true", "WEIR_CONFIG": writeFile(t, "[ward.secret_keys]\ntools = \"sk_1\"\n"),
	})
	if err := run(t.Context(), []string{"migrate"}, env); err != nil {
		t.Fatal(err)
	}
	db, err := cask.Open(postgres.Driver, cask.PoolConfig{URL: url}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for i, m := range []struct {
		app, user string
		disabled  bool
	}{{"tools", here, false}, {"tools", gone, false}, {"tools", agent, false}, {"tools", off, true}, {"other", gone, false}} {
		member := id(100 + i)
		if _, err := db.Exec(t.Context(), `INSERT INTO members (id, name, role, ward_app_id, ward_user_id, disabled, created_at, updated_at)
			VALUES (@id, @name, 'member', @app, @user, @off, now(), now())`, cask.Args{"id": member, "name": fmt.Sprintf("m%d", i), "app": m.app, "user": m.user, "off": m.disabled}); err != nil {
			t.Fatal(err)
		}
	}
	state := func() string {
		t.Helper()
		s, err := db.Get[string](t.Context(), "SELECT string_agg(name, ' ' ORDER BY name) FROM members WHERE NOT disabled")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	user := func(args ...string) (string, error) {
		out.Reset()
		err := run(t.Context(), append([]string{"user", "delete"}, args...), env)
		return out.String(), err
	}

	report, err := user("tools")
	if err != nil || !strings.Contains(report, gone+"  deleted at ward") || !strings.Contains(report, `would delete the access of member "m2"`) ||
		!strings.Contains(report, "Total: 2 to delete, 1 still at ward.") || state() != "m0 m1 m2 m4" {
		t.Fatalf("looking: %v\n%s\n%s", err, report, state())
	}
	if report, err = user("tools", gone, "-yes"); err != nil || !strings.Contains(report, "Total: 1 deleted") || state() != "m0 m2 m4" {
		t.Fatalf("one: %v\n%s\n%s", err, report, state())
	}
	if n, err := db.Get[int](t.Context(), "SELECT count(*) FROM audit_log WHERE action = 'disable' AND resource = 'member'"); err != nil || n != 1 {
		t.Errorf("%d audit entries, %v", n, err)
	}
	if report, err = user("tools", "-yes"); err != nil || !strings.Contains(report, "Total: 1 deleted, 1 still at ward.") || state() != "m0 m4" {
		t.Fatalf("the rest: %v\n%s\n%s", err, report, state())
	}
	for _, args := range [][]string{{"other"}, {"nobodys"}, {}} {
		if report, err := user(args...); err == nil || state() != "m0 m4" {
			t.Errorf("%v: accepted\n%s", args, report)
		}
	}
	if err := run(t.Context(), []string{"user"}, env); err == nil {
		t.Error("user without delete accepted")
	}
}
