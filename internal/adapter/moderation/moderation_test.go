package moderation

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type call struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

func serve(t *testing.T, h func(w http.ResponseWriter, r *http.Request, c call)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c call
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &c, json.RejectUnknownMembers(true)); err != nil {
			t.Error(err)
		}
		h(w, r, c)
	}))
	t.Cleanup(srv.Close)
	return New(Config{URL: srv.URL + "/v1/moderations", Key: "k", Model: "omni", Timeout: 5 * time.Second})
}

func results(w io.Writer, items ...string) {
	_, _ = io.WriteString(w, `{"id":"modr-1","model":"omni","results":[`+strings.Join(items, ",")+`]}`)
}

const fine = `{"flagged":false,"categories":{"violence":false},"category_scores":{"violence":0.01}}`

func TestModerate(t *testing.T) {
	calls := 0
	c := serve(t, func(w http.ResponseWriter, r *http.Request, c call) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/v1/moderations" || r.Header.Get("Authorization") != "Bearer k" || c.Model != "omni" {
			t.Errorf("%s %s %v", r.Method, r.URL, r.Header)
		}
		out := make([]string, len(c.Input))
		for i, text := range c.Input {
			if len(text) > maxInput || !utf8.ValidString(text) {
				t.Errorf("input of %d bytes", len(text))
			}
			out[i] = fine
			if strings.Contains(text, "bad") {
				out[i] = `{"flagged":true,"categories":{"violence":true,"hate":true,"sexual":false}}`
			}
			if text == "odd" {
				out[i] = `{"flagged":true,"categories":{}}`
			}
		}
		results(w, out...)
	})
	got, err := c.Moderate(t.Context(), []string{"hello", "", strings.Repeat("好", maxInput)})
	if err != nil || len(got) != 0 || calls != 1 {
		t.Errorf("%v %v, %d calls", got, err, calls)
	}
	many := make([]string, maxInputs+1)
	for i := range many {
		many[i] = "bad"
	}
	got, err = c.Moderate(t.Context(), append(many, "odd"))
	if err != nil || !slices.Equal(got, []string{"flagged", "hate", "violence"}) || calls != 3 {
		t.Errorf("%v %v, %d calls", got, err, calls)
	}
	// A form field may hold any bytes. They must not get a text past the
	// endpoint, or weir into a panic.
	if got, err = c.Moderate(t.Context(), []string{"bad \xff", strings.Repeat("\x80", 2*maxInput) + "odd"}); err != nil || !slices.Equal(got, []string{"hate", "violence"}) || calls != 4 {
		t.Errorf("not UTF-8: %v %v, %d calls", got, err, calls)
	}
	if got, err := c.Moderate(t.Context(), nil); err != nil || got != nil || calls != 4 {
		t.Errorf("nothing to moderate: %v %v", got, err)
	}
}

// An answer that is no verdict on every text is an error, never a pass.
func TestModerateFails(t *testing.T) {
	for name, h := range map[string]func(http.ResponseWriter, *http.Request, call){
		"status": func(w http.ResponseWriter, _ *http.Request, _ call) { http.Error(w, "echo secret text", 500) },
		"redirect": func(w http.ResponseWriter, r *http.Request, _ call) {
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		},
		"not JSON":   func(w http.ResponseWriter, _ *http.Request, _ call) { _, _ = io.WriteString(w, "secret text") },
		"no result":  func(w http.ResponseWriter, _ *http.Request, _ call) { results(w) },
		"no verdict": func(w http.ResponseWriter, _ *http.Request, _ call) { results(w, `{"categories":{}}`) },
		"huge": func(w http.ResponseWriter, _ *http.Request, _ call) {
			_, _ = io.WriteString(w, strings.Repeat(" ", maxAnswer+1))
		},
	} {
		if got, err := serve(t, h).Moderate(t.Context(), []string{"secret text"}); err == nil || got != nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	slow := serve(t, func(_ http.ResponseWriter, r *http.Request, _ call) { <-r.Context().Done() })
	slow.cfg.Timeout = 20 * time.Millisecond
	if _, err := slow.Moderate(t.Context(), []string{"x"}); err == nil {
		t.Error("no timeout")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := slow.Moderate(ctx, []string{"x"}); err == nil {
		t.Error("canceled")
	}
	if _, err := New(Config{URL: ":"}).Moderate(t.Context(), []string{"x"}); err == nil {
		t.Error("bad URL")
	}
}
