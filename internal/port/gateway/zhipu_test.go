package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A batch shares its trace across requests. Each rejection must identify
// the exact request and carry only that request's moderation result.
func TestZhipuRejectionsInOneTrace(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, body []byte) {
		level := 1
		if strings.Contains(string(body), "second") {
			level = 2
		}
		writeBody(w, 400, fmt.Sprintf(`{"error":{"code":1301},"contentFilter":[{"role":"user","level":%d}]}`, level))
	})
	p := newProvider("glm", "zhipu", map[string]string{"openai": up.srv.URL + "/v1"})
	rt := newRoute("web", routing.StrategyPriority, target(p.Name, "up-model", 0, 0))
	tr := newTraced(t, []upstream.Provider{p}, []routing.Route{rt})
	want := map[string]float64{"first": 1, "second": 2}
	var wg sync.WaitGroup
	for id := range want {
		wg.Go(func() {
			body := strings.Replace(fmt.Sprintf(chatBody, "web"), `"hi"`, `"`+id+`"`, 1)
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+tr.key)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Traceparent", "00-"+clientTrace+"-"+clientParent+"-01")
			r.Header.Set("X-Request-Id", id)
			w := httptest.NewRecorder()
			tr.srv.Config.Handler.ServeHTTP(w, r)
			if w.Code != 400 || !strings.Contains(w.Body.String(), contentRestricted) {
				t.Errorf("unexpected response: %d %s", w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	for line := range strings.Lines(tr.logs.String()) {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event["provider_code"] != "1301" {
			continue
		}
		id, _ := event["request_id"].(string)
		if level, ok := want[id]; !ok || event["trace_id"] != clientTrace || dig(event, "content_filter", 0, "level") != level {
			t.Errorf("unexpected rejection: %s", line)
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("missing rejections: %v", want)
	}
}

func TestZhipuRejectionLog(t *testing.T) {
	const (
		input  = `{"role":"user","level":0}`
		output = `{"role":"assistant","level":3}`
		denied = `"error":{"code":"1301","message":"private message"}`
	)
	for _, tc := range []struct {
		name, preset          string
		status                int
		fields, code, filters string
	}{
		{"input", "zhipu", 400, denied + `,"contentFilter":[{"role":"user","level":0,"text":"private input"}]`, "1301", `[` + input + `]`},
		{"output", "zhipu", 200, denied + `,"content_filter":[` + output + `]`, "1301", `[` + output + `]`},
		{"multiple", "zhipu", 200, `"code":1301,"message":"private message","contentFilter":[` + input + `,null,` + output + `],"content_filter":[` + input + `]`, "1301", `[` + input + `,` + output + `]`},
		{"ordinary chat", "zhipu", 200, denied + `,"contentFilter":[` + input + `]`, "1301", `[` + input + `]`},
		{"missing", "zhipu", 400, denied, "1301", ""},
		{"bad array", "zhipu", 400, denied + `,"contentFilter":"private detail"`, "1301", ""},
		{"bad entries", "zhipu", 200, denied + `,"content_filter":[{"role":"private role","level":2},{"role":"user"},{"role":"user","level":null},{"role":"user","level":-1},{"role":"user","level":4},{"role":"user","level":1.5},{"role":"user","level":"1"}]`, "1301", ""},
		{"unsafe request ID", "zhipu", 400, denied + `,"contentFilter":[` + input + `]`, "1301", `[` + input + `]`},
		{"other rejection", "zhipu", 400, `"error":{"code":"1210"},"contentFilter":[` + input + `]`, "1210", ""},
		{"other provider", "openai", 400, denied + `,"contentFilter":[` + input + `]`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				writeBody(w, tc.status, `{`+tc.fields+`}`)
			})
			p := newProvider("provider", tc.preset, map[string]string{"openai": up.srv.URL + "/v1"})
			rt := newRoute("web", routing.StrategyPriority, target(p.Name, "up-model", 0, 0))
			logs := &syncBuffer{}
			e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt}, func(o *Options) {
				o.Logger = slog.New(slog.NewJSONHandler(logs, nil))
			})
			searchPrice(e)
			body := strings.Replace(searchChat, `"force":true`, `"force":true,"raw":true`, 1)
			if tc.name == "ordinary chat" || tc.preset != "zhipu" {
				body = fmt.Sprintf(chatBody, "web")
			}
			headers := map[string]string{"Authorization": "Bearer " + e.key}
			if tc.name == "input" {
				headers["Authorization"] = "Bearer " + e.admin
				headers["X-Request-Id"] = "req-abc_321"
			}
			if tc.name == "unsafe request ID" {
				headers["X-Request-Id"] = "private request text"
			}
			r := e.do(http.MethodPost, "/v1/chat/completions", body, headers)
			if r.status != 400 || (dig(r.json, "error", "code") == contentRestricted) != (tc.code == "1301") || up.calls.Load() != 1 {
				t.Fatalf("status=%d calls=%d body=%s", r.status, up.calls.Load(), r.body)
			}
			if strings.Contains(r.body, "private") || strings.Contains(r.body, "contentFilter") || strings.Contains(r.body, "content_filter") || strings.Contains(r.body, "1301") {
				t.Fatalf("unsanitized client error: %s", r.body)
			}
			log := logs.String()
			if strings.Contains(log, "private") || strings.Contains(log, "真实问题") || strings.Contains(log, e.key) || strings.Contains(log, e.admin) {
				t.Fatalf("sensitive log data: %s", log)
			}
			rec := e.rec.last(t)
			if rec.RequestID == "" || rec.RequestID != r.header.Get("X-Request-Id") {
				t.Fatal("missing or inconsistent gateway request ID")
			}
			var events int
			for line := range strings.Lines(log) {
				var entry struct {
					Message   string         `json:"msg"`
					Code      string         `json:"provider_code"`
					Target    string         `json:"target"`
					RequestID string         `json:"request_id"`
					UsageID   string         `json:"usage_id"`
					Filters   jsontext.Value `json:"content_filter"`
				}
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatal(err)
				}
				if entry.Message != "upstream request rejected" {
					continue
				}
				events++
				if entry.Code != tc.code || entry.Target == "" || string(entry.Filters) != tc.filters {
					t.Errorf("wrong rejection metadata: %s", line)
				}
				if tc.name == "unsafe request ID" {
					if entry.RequestID != "" || entry.UsageID != rec.ID.String() {
						t.Errorf("missing safe usage correlation: %s", line)
					}
				} else if entry.RequestID != rec.RequestID {
					t.Errorf("wrong request ID: %s", line)
				}
			}
			if events > 1 || (events == 1) != (tc.code != "") {
				t.Errorf("got %d rejection events: %s", events, log)
			}
		})
	}
}
