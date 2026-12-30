package admin_test

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
	"github.com/luminyra/weir/sdk/go/admin"
)

func checkBody(t *testing.T, r *http.Request, want string) {
	t.Helper()
	got := read(t, r)
	var a, b any
	if json.Unmarshal([]byte(want), &a) != nil || json.Unmarshal([]byte(got), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("got body %s, want %s", got, want)
	}
}

func TestPatchSemantics(t *testing.T) {
	c := client(t, func(r *http.Request) (int, string) {
		switch strings.TrimPrefix(r.URL.EscapedPath(), "/weir/v1/admin/") {
		case "apps/id":
			checkBody(t, r, `{"disabled":false,"allowed":[],"allowed_providers":[],"safety_policy":null}`)
		case "providers/id":
			checkBody(t, r, `{"headers":{},"proxy_id":"proxy","quota":null}`)
		case "models/vendor%2Fmodel%20%3Fx":
			if r.URL.RawQuery != "" {
				t.Fatal("model name changed query")
			}
			checkBody(t, r, `{"context_window":0,"price":null}`)
		default:
			t.Fatalf("unexpected URL %v", r.URL)
		}
		return 200, `{"id":"id"}`
	})
	if _, err := c.UpdateApplication(t.Context(), "id", admin.ApplicationChange{
		Disabled: new(false), Allowed: []string{}, AllowedProviders: []string{}, SafetyPolicy: admin.Clear[string](),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateProvider(t.Context(), "id", admin.ProviderPatch{
		Headers: map[string]string{}, ProxyID: admin.Set("proxy"), Quota: admin.Clear[admin.QuotaSource](),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateModel(t.Context(), "vendor/model ?x", admin.ModelPatch{
		ContextWindow: new(0), Price: admin.Clear[toll.Price](),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestFiltersAndCursors(t *testing.T) {
	c := client(t, func(r *http.Request) (int, string) {
		if r.URL.Path == "/weir/v1/admin/keys" {
			want := url.Values{"after": {"a&b=+"}, "limit": {"5"}, "member": {"m 1"}, "application": {"a/b"}}
			if !reflect.DeepEqual(r.URL.Query(), want) {
				t.Errorf("query %v", r.URL.Query())
			}
			return 200, `{"keys":[{"id":"k"}],"next":"n&+"}`
		}
		want := url.Values{"from": {"2026-02-01T01:02:03.123+08:00"}, "session": {"a&b"}, "end_user": {"a+b"}, "split": {"model"}}
		if !reflect.DeepEqual(r.URL.Query(), want) {
			t.Errorf("query %v", r.URL.Query())
		}
		return 200, `{"total_requests":12,"total_cost":"2.50","rows":[]}`
	})
	page, err := c.ListKeys(t.Context(), admin.KeyQuery{Limit: 5, After: "a&b=+", Member: "m 1", Application: "a/b"})
	if err != nil || page.Next != "n&+" || len(page.Items) != 1 || page.Items[0].ID != "k" {
		t.Fatalf("page %+v: %v", page, err)
	}
	report, err := c.Usage(t.Context(), admin.UsageQuery{
		From:    time.Date(2026, 2, 1, 1, 2, 3, 123000000, time.FixedZone("", 8*3600)),
		Session: "a&b", EndUser: "a+b", Split: "model",
	})
	if err != nil || report.TotalRequests != 12 || report.TotalCost != 250*toll.Cent {
		t.Fatalf("usage %+v: %v", report, err)
	}
}

func TestLinkedApplication(t *testing.T) {
	const issuer = "https://ward.test"
	c := client(t, func(r *http.Request) (int, string) {
		q := r.URL.Query()
		if q.Get("ward_issuer") != issuer || len(q) != 2 {
			t.Fatalf("query %v", q)
		}
		if q.Get("ward_app_id") == "none" {
			return 200, `{"apps":[]}`
		}
		return 200, `{"apps":[{"id":"id","ward_issuer":"https://ward.test","ward_app_id":"a+b"}]}`
	})
	if a, err := c.LinkedApplication(t.Context(), issuer, "a+b"); err != nil || a == nil || a.ID != "id" {
		t.Errorf("link %+v: %v", a, err)
	}
	if a, err := c.LinkedApplication(t.Context(), issuer, "none"); err != nil || a != nil {
		t.Errorf("missing %+v: %v", a, err)
	}
	if a, err := c.LinkedApplication(t.Context(), issuer, "other"); !errors.Is(err, weir.ErrUnexpected) || a != nil {
		t.Errorf("wrong link %+v: %v", a, err)
	}
}

func TestBudgetAmounts(t *testing.T) {
	c := client(t, func(r *http.Request) (int, string) {
		checkBody(t, r, `{"limits":[{"window":"day","max":"1.25"}]}`)
		return 200, `{"subject":"member:m","limits":[{"window":"day","max":"1.25","spent":"0.000000001","reserved":"0"}]}`
	})
	b, err := c.PutBudget(t.Context(), "member:m", admin.BudgetRequest{Limits: []admin.Limit{{Window: "day", Max: 125 * toll.Cent}}})
	if err != nil || b.Subject != "member:m" || len(b.Limits) != 1 {
		t.Fatalf("budget %+v: %v", b, err)
	}
	l := b.Limits[0]
	if l.Max != 125*toll.Cent || l.Spent == nil || *l.Spent != 1 || l.Reserved == nil || *l.Reserved != 0 {
		t.Errorf("limit %+v", l)
	}
}

func TestExplicitActions(t *testing.T) {
	c := client(t, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/weir/v1/admin/members/m/readmit":
			checkBody(t, r, `{"confirm":true}`)
			return 200, `{"id":"m"}`
		case "/weir/v1/admin/gateways/publish":
			checkBody(t, r, `{"revision":0,"draft":"d"}`)
			return 200, `{"ok":true}`
		case "/weir/v1/admin/gateways/drain":
			checkBody(t, r, `{"id":"g","draining":false}`)
			return 200, `{"ok":false}`
		}
		t.Fatalf("unexpected URL %v", r.URL)
		return 500, ""
	})
	if _, err := c.ReadmitMember(t.Context(), "m"); err != nil {
		t.Fatal(err)
	}
	if err := c.PublishGateway(t.Context(), admin.PublishRequest{Draft: "d"}); err != nil {
		t.Fatal(err)
	}
	if err := c.DrainGateway(t.Context(), admin.DrainRequest{ID: "g"}); !errors.Is(err, weir.ErrUnexpected) {
		t.Fatal(err)
	}
}

func TestOAuthCompletion(t *testing.T) {
	for _, tt := range []struct {
		status int
		reply  string
		valid  bool
	}{
		{202, `{"status":"pending"}`, true},
		{201, `{"id":"c","secret":"discarded"}`, true},
		{201, `{"status":"pending"}`, false},
		{202, `{"id":"c"}`, false},
		{202, `{"status":"pending","id":"c"}`, false},
		{201, `{}`, false},
	} {
		c := client(t, func(*http.Request) (int, string) { return tt.status, tt.reply })
		got, err := c.CompleteOAuth(t.Context(), "p", admin.OAuthComplete{})
		switch {
		case !tt.valid:
			if !errors.Is(err, weir.ErrUnexpected) || got.Pending || got.Credential != nil {
				t.Errorf("invalid reply %+v: %v", tt, err)
			}
		case err != nil:
			t.Error(err)
		case tt.status == 202:
			if !got.Pending || got.Credential != nil {
				t.Error("device authorization should remain pending")
			}
		default:
			if got.Pending || got.Credential == nil || got.Credential.ID != "c" {
				t.Fatal("missing OAuth credential")
			}
			data, err := json.Marshal(got.Credential)
			if err != nil || strings.Contains(string(data), "discarded") {
				t.Error("unexpected credential field")
			}
		}
	}
}

func TestKeyIssuance(t *testing.T) {
	for _, body := range []string{`{"key":"once","record":{"id":"k"}}`, `{"key":"once"}`, `{"record":{"id":"k"}}`} {
		c := client(t, func(r *http.Request) (int, string) {
			checkBody(t, r, `{"member":"m","application":"a","allowed":["chat"]}`)
			return 201, body
		})
		key, err := c.CreateKey(t.Context(), admin.CreateKeyRequest{Member: "m", Application: "a", Allowed: []string{"chat"}})
		if strings.Contains(body, "once") && strings.Contains(body, "record") {
			if err != nil || key.Key != "once" || key.Record.ID != "k" {
				t.Error("missing issued key")
			}
		} else if !errors.Is(err, weir.ErrUnexpected) || key.Key != "" || key.Record.ID != "" {
			t.Error("incomplete issuance accepted")
		}
	}
}

func TestAdminErrorHidesDetails(t *testing.T) {
	c := client(t, func(*http.Request) (int, string) {
		return 403, `{"code":"PERMISSION_DENIED","detail":"upstream secret","details":[{"reason":"DENIED"}]}`
	})
	_, err := c.CreateProvider(t.Context(), admin.CreateProviderRequest{})
	e, ok := errors.AsType[*weir.Error](err)
	if !ok || !errors.Is(err, weir.ErrForbidden) || e.Status != 403 || e.Code != "PERMISSION_DENIED" || e.Reason != "DENIED" || e.Message != "" || strings.Contains(err.Error(), "secret") {
		t.Error("administrator refusal should retain classification but omit detail")
	}
}

func TestRetryReadsOnly(t *testing.T) {
	reads, writes := 0, 0
	c := client(t, func(r *http.Request) (int, string) {
		if r.Method == "GET" {
			reads++
			if reads == 2 {
				return 200, `{"routes":5}`
			}
		} else {
			writes++
		}
		return 503, `{}`
	})
	if _, err := c.CreateProject(t.Context(), admin.CreateProjectRequest{}); !errors.Is(err, weir.ErrUnavailable) || writes != 1 {
		t.Errorf("%d writes: %v", writes, err)
	}
	if status, err := c.Status(t.Context()); err != nil || reads != 2 || status.Routes != 5 {
		t.Errorf("%d reads: %v", reads, err)
	}
}

func TestInvalidArguments(t *testing.T) {
	c := client(t, func(*http.Request) (int, string) { t.Fatal("invalid request reached transport"); return 500, "" })
	for _, id := range []string{"", ".", "..", " id", "a\nb", "a\\b"} {
		if _, err := c.GetProvider(t.Context(), id); !errors.Is(err, weir.ErrArgument) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := c.ListModels(t.Context(), admin.PageQuery{Limit: -1}); !errors.Is(err, weir.ErrArgument) {
		t.Error(err)
	}
	if _, err := c.LinkedApplication(t.Context(), "issuer", ""); !errors.Is(err, weir.ErrArgument) {
		t.Error(err)
	}
}

func TestInvalidPages(t *testing.T) {
	for _, reply := range []string{`{}`, `{"keys":null}`, `{"keys":[],"next":5}`, `[]`, `{`} {
		c := client(t, func(*http.Request) (int, string) { return 200, reply })
		if _, err := c.ListKeys(t.Context(), admin.KeyQuery{}); !errors.Is(err, weir.ErrUnexpected) {
			t.Errorf("reply %s: %v", reply, err)
		}
	}
}
