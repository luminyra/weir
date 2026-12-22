//go:build integration

package admin_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/usage"

	"github.com/luminyra/weir/internal/application/page"
)

// A content policy is made, tried, put on an application and a route,
// enforced, and kept while it is in use; its words stay out of the audit
// log and what it finds out of the usage log.
func TestSafetyPolicies(t *testing.T) {
	var mu sync.Mutex
	var sent []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body := string(data)
		mu.Lock()
		sent = append(sent, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"write to bob@example.com"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	defer up.Close()
	records := make(recording, 8)
	h := newHarness(t, records)
	const at = "/weir/v1/admin/"
	op := func(status int, method, path, body string) reply {
		t.Helper()
		return h.must(status, h.call(h.admin, method, at+path, body))
	}
	pii := str(op(201, "POST", "safety-policies", `{"name":"pii","detectors":{"email":"mask"}}`).v, "id")
	r := op(201, "POST", "safety-policies", `{"name":"words","check_response":false,"word_lists":[{"name":"plans","action":"block","words":["Project Heron","苍鹭计划"]}]}`)
	words := str(r.v, "id")
	if r.v["check_request"] != true || r.v["check_response"] != false {
		t.Errorf("created: %s", r.body)
	}
	op(409, "POST", "safety-policies", `{"name":"PII","detectors":{"email":"log"}}`)
	for _, bad := range []string{
		`{"name":"x","detectors":{"iris":"log"}}`, `{"name":"x","detectors":{"email":"shout"}}`, `{"name":"x","moderation":"block"}`,
		`{"name":"x","word_lists":[{"name":"l","action":"log","words":[]}]}`, `{"name":"x","bogus":1}`,
	} {
		op(400, "POST", "safety-policies", bad)
	}
	if r = op(200, "GET", "safety-policies?limit=1", ""); len(list(r.v, "policies")) != 1 || str(r.v, "next") == "" {
		t.Errorf("list: %s", r.body)
	}
	r = op(200, "POST", "safety-policies/pii/test", `{"text":"to a@example.com"}`)
	if str(r.v, "text") != "to *************" || r.v["blocked"] != false || len(list(r.v, "findings")) != 1 {
		t.Errorf("test: %s", r.body)
	}
	if r = op(200, "POST", "safety-policies/words/test", `{"text":"about PROJECT HERON"}`); r.v["blocked"] != true || r.v["text"] != "" {
		t.Errorf("test: %s", r.body)
	}
	op(404, "POST", "safety-policies/nope/test", `{"text":"x"}`)
	if r = op(200, "PATCH", "safety-policies/words", `{"description":"code names"}`); len(list(r.v, "word_lists")) != 1 {
		t.Errorf("words lost: %s", r.body)
	}

	op(201, "POST", "providers", `{"name":"p","preset":"openai-compatible","endpoints":{"openai":"`+up.URL+`/v1"},"credential":"sk"}`)
	op(201, "POST", "routes", `{"name":"chat","targets":[{"provider":"p","model":"m"}],"safety_policy":"`+pii+`"}`)
	if r = op(200, "PATCH", "apps/default", `{"safety_policy":"`+words+`"}`); str(r.v, "safety_policy") != words {
		t.Errorf("application: %s", r.body)
	}
	op(400, "PATCH", "apps/default", `{"safety_policy":"018f0000-0000-7000-8000-000000000000"}`)
	op(400, "PATCH", "routes/chat", `{"safety_policy":"018f0000-0000-7000-8000-000000000000"}`)

	r = h.must(400, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"the 苍鹭计划"}]}`))
	if str(r.v, "error", "code") != "content_blocked" || strings.Contains(r.body, "苍鹭") {
		t.Errorf("blocked: %s", r.body)
	}
	r = h.must(200, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"I am a@example.com"}]}`))
	if !strings.Contains(r.body, "write to ***************") || strings.Contains(r.body, "bob@") {
		t.Errorf("answer: %s", r.body)
	}
	mu.Lock()
	if len(sent) != 1 || strings.Contains(sent[0], "a@example.com") {
		t.Errorf("upstream got %v", sent)
	}
	mu.Unlock()
	got := []usage.Record{<-records, <-records}
	if err := h.st.InsertUsage(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	stored, err := h.st.UsagePage(t.Context(), reports.UsageFilter{}, page.Query{})
	if err != nil || len(stored.Items) != 2 || len(stored.Items[0].Safety)+len(stored.Items[1].Safety) != 3 {
		t.Errorf("usage %+v %v", stored.Items, err)
	}
	r = op(200, "GET", "usage/recent", "")
	if !strings.Contains(r.body, `"rule":"words:plans"`) || strings.Contains(r.body, "example.com") || strings.Contains(r.body, "苍鹭") {
		t.Errorf("recent: %s", r.body)
	}

	// A policy in use stays; one that is taken off goes.
	op(400, "DELETE", "safety-policies/pii", "")
	op(200, "PATCH", "safety-policies/pii", `{"disabled":true}`)
	r = h.must(200, h.call(h.admin, "POST", "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"hi"}]}`))
	if !strings.Contains(r.body, "bob@") {
		t.Errorf("disabled policy: %s", r.body)
	}
	if r = op(200, "PATCH", "routes/chat", `{"safety_policy":null}`); r.v["safety_policy"] != nil {
		t.Errorf("route: %s", r.body)
	}
	op(204, "DELETE", "safety-policies/pii", "")
	op(200, "PATCH", "apps/default", `{"safety_policy":null}`)
	op(204, "DELETE", "safety-policies/words", "")
	op(404, "GET", "safety-policies/words", "")
	if r = op(200, "GET", "audit?limit=100", ""); !strings.Contains(r.body, `"safety_policy"`) || strings.Contains(r.body, "Heron") {
		t.Errorf("audit: %s", r.body)
	}
	select {
	case <-records:
	case <-time.After(5 * time.Second):
		t.Error("no record of the last request")
	}
}
