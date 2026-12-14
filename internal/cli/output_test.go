package cli

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestAdminTables(t *testing.T) {
	a := newAPI(t)
	a.reply = func(r *http.Request) (int, string) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/members") && r.URL.Query().Get("after") == "":
			return 200, `{"members":[{"id":"m1","name":"alice","email":"a@example.com","role":"admin","disabled":false}],"next":"c1"}`
		case strings.HasSuffix(r.URL.Path, "/members"):
			return 200, `{"members":[{"id":"m2","name":"bob","role":"member","disabled":true}]}`
		case strings.HasSuffix(r.URL.Path, "/routes"):
			return 200, `{"routes":[{"id":"r1","name":"chat","strategy":"priority","sticky":true,"stickiness":"auto","targets":[{"provider":"a","model":"x"},{"route":"b"}]}]}`
		case strings.HasSuffix(r.URL.Path, "/things"):
			return 200, `{"things":[{"b":[1,2],"a":{"k":"v"},"c":["p","q"]}]}`
		}
		return 200, `{"name":"alice","limits":[],"nested":{"x":1},"none":null}`
	}
	env, out, errOut := testEnv(t, map[string]string{"WEIR_SERVER": a.srv.URL, "WEIR_KEY": "k"})
	env.IsTerminal = true

	if err := Admin(t.Context(), []string{"members", "-limit", "1"}, env); err != nil {
		t.Fatal(err)
	}
	if got := a.last(); got.query != "limit=1" {
		t.Errorf("query %q", got.query)
	}
	if s := out.String(); !strings.Contains(s, "ID") || !strings.Contains(s, "EMAIL") || !strings.Contains(s, "alice") || strings.Contains(s, "{") {
		t.Errorf("members table:\n%s", s)
	}
	if !strings.Contains(errOut.String(), "-after c1") {
		t.Errorf("next cursor not shown: %s", errOut.String())
	}

	out.Reset()
	if err := Admin(t.Context(), []string{"members", "-after", "c1", "-query", "member=alice"}, env); err != nil {
		t.Fatal(err)
	}
	if got := a.last(); !strings.Contains(got.query, "after=c1") || !strings.Contains(got.query, "member=alice") {
		t.Errorf("query %q", got.query)
	}

	// -all joins the pages.
	out.Reset()
	if err := Admin(t.Context(), []string{"members", "-all", "-o", "json"}, env); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "alice") || !strings.Contains(s, "bob") || strings.Contains(s, "next") {
		t.Errorf("all pages:\n%s", s)
	}

	out.Reset()
	if err := Admin(t.Context(), []string{"routes"}, env); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "a/x,route:b") || !strings.Contains(s, "STICKINESS") || !strings.Contains(s, "auto") {
		t.Errorf("routes table:\n%s", s)
	}
	out.Reset()
	if err := Admin(t.Context(), []string{"things"}, env); err == nil {
		t.Error("unknown resource accepted")
	}
	out.Reset()
	if err := Admin(t.Context(), []string{"budgets", "get", "member:alice"}, env); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "name    alice") || !strings.Contains(s, `{"x":1}`) || !strings.Contains(s, "none    -") {
		t.Errorf("object table:\n%s", s)
	}

	// Not a terminal: JSON.
	env.IsTerminal = false
	out.Reset()
	if err := Admin(t.Context(), []string{"members"}, env); err != nil || !strings.Contains(out.String(), `"name": "alice"`) {
		t.Errorf("json: %v %s", err, out.String())
	}
	if err := Admin(t.Context(), []string{"members", "-o", "xml"}, env); !errors.Is(err, ErrUsage) {
		t.Errorf("-o xml: %v", err)
	}
	if err := Admin(t.Context(), []string{"members", "-query", "%zz"}, env); !errors.Is(err, ErrUsage) {
		t.Errorf("bad query: %v", err)
	}
}

func TestCells(t *testing.T) {
	var b strings.Builder
	if err := printRows(&b, "things", nil); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		`""`: "-", `null`: "-", `"x"`: "x", `3`: "3", `true`: "true", `[]`: "-", `["a","b"]`: "a,b",
		`[1,2]`: "[1,2]", `{"a": 1}`: `{"a":1}`, `"` + strings.Repeat("y", 10) + `"`: strings.Repeat("y", 10),
	} {
		if got := cell([]byte(in)); got != want {
			t.Errorf("cell(%s) = %q, want %q", in, got, want)
		}
	}
	if got := cell([]byte(`[` + strings.Repeat(`1,`, 60) + `1]`)); !strings.HasSuffix(got, "...") {
		t.Errorf("long cell %q", got)
	}
	if cell(nil) != "-" {
		t.Error("absent cell")
	}
	b.Reset()
	if err := printOutput(Env{Stdout: &b}, formatTable, []byte(`{"things":[{"z":1,"a":"x"}]}`)); err != nil || !strings.HasPrefix(b.String(), "A") {
		t.Errorf("generic columns:\n%s %v", b.String(), err)
	}
	b.Reset()
	if err := printOutput(Env{Stdout: &b}, formatTable, []byte(`not json`)); err != nil || b.String() != "not json" {
		t.Errorf("fallback %q", b.String())
	}
	b.Reset()
	if err := printOutput(Env{Stdout: &b}, formatTable, []byte(`{"a":[1],"b":[2]}`)); err != nil || !strings.Contains(b.String(), "a  [1]") {
		t.Errorf("two lists %q", b.String())
	}
}
