package weir_test

import (
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
)

func config(tok token, tr roundTrip) weir.ClientConfig {
	return weir.ClientConfig{URL: "https://weir.test", Tokens: tok, HTTP: &http.Client{Transport: tr}}
}

const report = `{"from":"2026-12-12T00:00:00Z","to":"2026-12-13T00:00:00Z",
"rows":[{"group":"alice","name":"Alice","split":"model","requests":2,"cost":"0.001000001","estimated_cost":"0.000000001",
"output_images":2,"audio_tokens":3,"web_search_calls":4,"duration_p95_ms":42,"unknown_requests":1}],
"total_requests":2,"total_cost":"0.001000001"}`

func TestUsage(t *testing.T) {
	from := time.Date(2026, time.December, 12, 8, 0, 0, 0, time.FixedZone("SGT", 8*3600))
	to := from.AddDate(0, 0, 1)
	q := url.Values{"from": {"2026-12-12T00:00:00Z"}, "to": {"2026-12-13T00:00:00Z"}, "by": {"member"}, "split": {"model"}, "session": {"a+& b"}}
	var asked atomic.Int32
	resp := func(path, auth, body string) roundTrip {
		return func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || r.URL.Path != path || !reflect.DeepEqual(q, r.URL.Query()) || r.Header.Get("Authorization") != "Bearer "+auth {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			}
			return says(&asked, 200, body)(r)
		}
	}
	c := client(t, resp("/weir/v1/app/usage", "a.b.c", report))
	got, err := c.Usage(t.Context(), weir.UsageQuery{From: from, To: to, By: "member", Split: "model", Session: "a+& b"})
	if err != nil || got.TotalCost != toll.Milli+1 || got.TotalRequests != 2 || len(got.Rows) != 1 || !got.From.Equal(from) {
		t.Fatal(got, err)
	}
	if row := got.Rows[0]; row.EstimatedCost != 1 || row.UnknownRequests != 1 || row.OutputImages != 2 || row.AudioTokens != 3 || row.WebSearchCalls != 4 || row.DurationP95MS != 42 {
		t.Fatal(row)
	}

	q.Set("project", "tools")
	m, err := weir.NewMember(config("ward.user.session", resp("/weir/v1/me/usage", "ward.user.session", report)))
	if err != nil {
		t.Fatal(err)
	}
	own, err := m.Usage(t.Context(), weir.MemberUsageQuery{From: from, To: to, By: "member", Split: "model", Session: "a+& b", Project: "tools"})
	if err != nil || !reflect.DeepEqual(own, got) {
		t.Fatal(own, err)
	}

	q.Del("project")
	q.Del("session")
	q.Set("by", "end_user")
	q.Set("limit", "3")
	q.Set("after", "a+&/=")
	q.Set("end_user", "alice")
	q.Set("resource", "doc1")
	body := strings.TrimSuffix(report, "}") + `,"resource":"doc1","daily_limit":"0.5","next":"page2"}`
	e, err := weir.NewEndUsers(config("app-key", resp("/weir/v1/me/end-users/usage", "app-key", body)))
	if err != nil {
		t.Fatal(err)
	}
	page, err := e.Usage(t.Context(), weir.EndUserUsageQuery{From: from, To: to, By: "end_user", Split: "model", EndUser: "alice", Resource: "doc1", Limit: 3, After: "a+&/="})
	if err != nil || page.Next != "page2" || page.Resource != "doc1" || page.DailyLimit != 50*toll.Cent || asked.Load() != 3 {
		t.Fatal(page, err)
	}
}

func TestInvalidUsage(t *testing.T) {
	if _, err := weir.NewEndUsers(weir.ClientConfig{}); err == nil {
		t.Error("missing config")
	}
	var n atomic.Int32
	e, err := weir.NewEndUsers(config("app-key", says(&n, 200, report)))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []weir.EndUserUsageQuery{{Limit: -1}, {Resource: "doc"}, {By: "model", After: "p"}} {
		if _, err := e.Usage(t.Context(), q); !errors.Is(err, weir.ErrArgument) || n.Load() != 0 {
			t.Error(q, err)
		}
	}
	_, err = e.Usage(t.Context(), weir.EndUserUsageQuery{EndUser: "alice", Resource: "doc"})
	if !errors.Is(err, weir.ErrUnexpected) {
		t.Error("ignored resource", err)
	}
	for _, body := range []string{"null", "{}", "bad", strings.Replace(report, "0.001000001", "2", 1), strings.Replace(report, "0.001000001", "0", 1)} {
		if _, err := client(t, says(&n, 200, body)).Usage(t.Context(), weir.UsageQuery{}); !errors.Is(err, weir.ErrUnexpected) {
			t.Error(body, err)
		}
	}
}

func TestEmptyUsage(t *testing.T) {
	const empty = `{"from":"2026-12-12T00:00:00Z","to":"2026-12-13T00:00:00Z","rows":[],"total_requests":0,"total_cost":"0"}`
	var n atomic.Int32
	read := func(body string) error {
		_, err := client(t, says(&n, 200, body)).Usage(t.Context(), weir.UsageQuery{})
		return err
	}
	if err := read(empty); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"rows", "total_cost", "total_requests", "from", "to"} {
		if err := read(strings.Replace(empty, field, "missing", 1)); !errors.Is(err, weir.ErrUnexpected) {
			t.Error(field, err)
		}
	}
}
