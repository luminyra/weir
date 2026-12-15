package cli

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestMe(t *testing.T) {
	a := newAPI(t)
	env, out, errOut := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL, "WEIR_TOKEN": "a.b.c"})
	for _, c := range []struct {
		args               []string
		method, path, body string
	}{
		{nil, "GET", "/weir/v1/me", ""},
		{[]string{"keys"}, "GET", "/weir/v1/me/keys", ""},
		{[]string{"budgets"}, "GET", "/weir/v1/me/budgets", ""},
		{[]string{"keys", "create"}, "POST", "/weir/v1/me/keys", "{}"},
		{[]string{"keys", "create", "name=laptop"}, "POST", "/weir/v1/me/keys", `{"name":"laptop"}`},
		{[]string{"keys", "revoke", "k1"}, "DELETE", "/weir/v1/me/keys/k1", ""},
	} {
		if err := Me(t.Context(), c.args, env); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		got := a.last()
		if got.method != c.method || got.path != c.path || got.auth != "Bearer a.b.c" || got.body != c.body {
			t.Errorf("%v: %+v", c.args, got)
		}
	}
	if !strings.Contains(out.String(), "ok") {
		t.Errorf("output %q", out)
	}
	a.reply = func(*http.Request) (int, string) { return 201, `{"key":"weir_x_y","record":{"id":"x"}}` }
	if err := Me(t.Context(), []string{"keys", "create"}, env); err != nil || !strings.Contains(errOut.String(), "shown only once") {
		t.Errorf("create: %v %q", err, errOut)
	}
	for _, args := range [][]string{{"-h"}, {"keys", "revoke"}, {"other"}} {
		if err := Me(t.Context(), args, env); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
	bare, _, _ := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL})
	if err := Me(t.Context(), nil, bare); !errors.Is(err, ErrUsage) {
		t.Errorf("no credential: %v", err)
	}
}
