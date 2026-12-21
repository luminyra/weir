package gateway

import (
	"context"
	"encoding/json/v2"
	"github.com/luminyra/weir/internal/domain/routing"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestZhipuAdvertisesCredentialCooldown(t *testing.T) {
	for _, tc := range []struct{ hint, want string }{{"", "30"}, {"invalid", "30"}, {"0", "1"}, {"15", "15"}} {
		t.Run("hint="+tc.hint, func(t *testing.T) {
			up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				if tc.hint != "" {
					w.Header().Set("Retry-After", tc.hint)
				}
				writeBody(w, 429, `{"error":{"code":"1302","message":"busy"}}`)
			})
			e := searchEnv(t, newProvider("glm", "zhipu", map[string]string{"openai": up.srv.URL + "/v1"}), "")
			for range 2 {
				r := e.post("/v1/chat/completions", searchChat)
				if r.status != 429 || r.header.Get("Retry-After") != tc.want || up.calls.Load() != 1 {
					t.Fatalf("status=%d wait=%q calls=%d", r.status, r.header.Get("Retry-After"), up.calls.Load())
				}
			}
		})
	}

}

func TestVerifiedKimiMissedTool(t *testing.T) {
	for _, recoverable := range []bool{true, false} {
		var turns, searches atomic.Int32
		up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
			if r.URL.Path == "/v1/tools/search_pro" {
				searches.Add(1)
				if !strings.Contains(string(body), `"text_query":"model query"`) {
					t.Error("not the model's query")
				}
				writeBody(w, 200, `{"search_results":[{"url":"https://source.example/a","title":"A"}]}`)
				return
			}
			var req map[string]any
			if err := json.Unmarshal(body, &req); err != nil {
				t.Error(err)
			}
			n := turns.Add(1)
			if n <= 2 {
				if dig(req, "tool_choice", "function", "name") != "web_search" || dig(req, "thinking", "type") != "disabled" || dig(req, "messages", 0, "content") != "q" {
					t.Errorf("turn %d: %s", n, body)
				}
				if n == 1 || !recoverable {
					writeBody(w, 200, `{"id":"skip","model":"up-model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"unverified answer"}}]}`)
					return
				}
				writeBody(w, 200, `{"id":"tool","model":"up-model","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"model query\"}"}}]}}]}`)
				return
			}
			if !strings.Contains(string(body), `source.example`) || strings.Contains(string(body), "unverified answer") {
				t.Error("bad search context")
			}
			writeBody(w, 200, `{"id":"final","model":"up-model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Evidence [ref_1]"}}]}`)
		})
		p := paced("kimi", "moonshot", up.srv.URL+"/v1", 600, 500)
		p.Credentials[0].MaxConcurrency = 15
		p.WebSearch = &upstream.WebSearch{Mode: upstream.WebSearchNative, Adapter: upstream.SearchKimiTools}
		rt := newRoute("web", routing.StrategyPriority, target(p.Name, "up-model", 0, 0))
		rt.WebSearch = "native"
		slots := &losingSlots{}
		pacer := &kimiPacer{t: t, credential: p.Credentials[0].ID}
		e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt}, func(o *Options) {
			o.CredentialPacer = pacer
			o.CredentialSlots = slots
		})
		searchPrice(e)
		r := e.post("/v1/chat/completions", `{"model":"web","messages":[{"role":"user","content":"q"}],"thinking":{"type":"disabled"},"weir_web_search":{"force":true,"require_evidence":true,"raw":true,"max_searches":2}}`)
		slots.mu.Lock()
		held := slots.held
		slots.mu.Unlock()
		if held != 1 {
			t.Fatalf("expected one concurrency slot across turns, got %d", held)
		}
		if pacer.model.Load() != turns.Load() || pacer.search.Load() != searches.Load() {
			t.Fatalf("pacing reservations model=%d search=%d, actual calls model=%d search=%d", pacer.model.Load(), pacer.search.Load(), turns.Load(), searches.Load())
		}
		if recoverable {
			if r.status != 200 || searches.Load() != 1 || turns.Load() != 3 || dig(r.json, "weir_web_search", "sources", 0, "url") != "https://source.example/a" {
				t.Fatalf("turns=%d searches=%d status=%d %s", turns.Load(), searches.Load(), r.status, r.body)
			}
		} else if r.status != 502 || searches.Load() != 0 || turns.Load() != 2 || dig(r.json, "error", "code") != upstream.SearchMissing {
			t.Fatalf("unverified: turns=%d status=%d %s", turns.Load(), r.status, r.body)
		}
	}
}

// The recovery turn shares the model quota. The search API has its own clock.
type kimiPacer struct {
	t             *testing.T
	credential    uuid.UUID
	model, search atomic.Int32
}

func (p *kimiPacer) PaceCredential(_ context.Context, id uuid.UUID, kind string, interval, _ time.Duration) (time.Duration, bool, error) {
	if id != p.credential {
		p.t.Error("credential changed during search")
	}
	switch {
	case kind == upstream.PaceModel && interval == 600*time.Millisecond:
		p.model.Add(1)
	case kind == upstream.PaceSearch && interval == 500*time.Millisecond:
		p.search.Add(1)
	default:
		p.t.Errorf("unexpected pace %s %s", kind, interval)
	}
	return 0, true, nil
}

func TestKimiRecoveryTurnCooldown(t *testing.T) {
	var calls atomic.Int32
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		if calls.Add(1) == 1 {
			writeBody(w, 200, `{"id":"skip","model":"up-model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"unverified"}}]}`)
			return
		}
		w.Header().Set("Retry-After", "17")
		writeBody(w, 429, `{"error":{"message":"busy"}}`)
	})
	p := newProvider("kimi", "moonshot", map[string]string{"openai": up.srv.URL + "/v1"})
	p.WebSearch = &upstream.WebSearch{Mode: upstream.WebSearchNative, Adapter: upstream.SearchKimiTools}
	e := searchEnv(t, p, "native")
	for range 2 {
		r := e.post("/v1/chat/completions", `{"model":"web","messages":[{"role":"user","content":"q"}],"thinking":{"type":"disabled"},"weir_web_search":{"force":true,"require_evidence":true}}`)
		if r.status != 429 || r.header.Get("Retry-After") != "17" || calls.Load() != 2 {
			t.Fatalf("status=%d wait=%q calls=%d", r.status, r.header.Get("Retry-After"), calls.Load())
		}
	}
}

func TestZhipuErrorCode(t *testing.T) {
	for raw, want := range map[string]string{
		`{"error":{"code":"1210","message":"private text"}}`: "1210",
		`{"error":{"code":"1210: private text"}}`:            "",
		`{"error":{"code":"123456789"}}`:                     "",
		`{"error":{"code":"text"}}`:                          "",
		`{"error":{"message":"1210"}}`:                       "",
	} {
		if code := zhipuErrorCode([]byte(raw)); code != want {
			t.Errorf("code %q, want %q", code, want)
		}
	}
}
