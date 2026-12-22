package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// paced is a provider whose one credential paces its calls.
func paced(name, preset, base string, model, search int) upstream.Provider {
	p := newProvider(name, preset, map[string]string{"openai": base})
	p.Credential = ""
	p.Credentials = []upstream.Credential{{ID: uuid.NewV7(), ProviderID: p.ID, Label: "default", Secret: "sk-" + name,
		MinIntervalMillis: model, SearchMinIntervalMillis: search}}
	return p
}

const chatHi = `{"model":"chat","messages":[{"role":"user","content":"hi"}]}`

// Without a route queue, a request that would have to wait for a paced
// credential is refused at once with when to come back.
func TestPaceWithoutQueue(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{paced("p", "openai-compatible", up.srv.URL+"/v1", 60000, 0)},
		[]routing.Route{newRoute("chat", routing.StrategyPriority, target("p", "up-model", 0, 0))})
	if r := e.post("/v1/chat/completions", chatHi); r.status != 200 {
		t.Fatalf("first %d %s", r.status, r.body)
	}
	r := e.post("/v1/chat/completions", chatHi)
	if r.status != 429 || e.rec.last(t).ErrorKind != "credential_pace" || up.calls.Load() != 1 {
		t.Fatalf("second %d %s %s", r.status, r.body, e.rec.last(t).ErrorKind)
	}
	if ra := r.header.Get("Retry-After"); ra != "60" && ra != "59" {
		t.Errorf("Retry-After %q", ra)
	}
}

// With a route queue, a request waits for the credential's next start,
// as long as the queue lets it.
func TestPaceWaitsInQueue(t *testing.T) {
	up := newFake(t, openAIUpstream)
	rt := newRoute("chat", routing.StrategyPriority, target("p", "up-model", 0, 0))
	rt.QueueLimit, rt.QueueWaitMillis = 4, 2000
	e := newEnv(t, []upstream.Provider{paced("p", "openai-compatible", up.srv.URL+"/v1", 300, 0)}, []routing.Route{rt})
	if r := e.post("/v1/chat/completions", chatHi); r.status != 200 {
		t.Fatalf("first %d %s", r.status, r.body)
	}
	start := time.Now()
	if r := e.post("/v1/chat/completions", chatHi); r.status != 200 {
		t.Fatalf("second %d %s", r.status, r.body)
	}
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Errorf("the second request did not wait: %v", d)
	}
	waited := false
	for _, ev := range e.rec.last(t).RoutingEvents {
		waited = waited || (ev.Action == "wait" && ev.Reason == "credential_pace" && ev.WaitMillis > 0)
	}
	if !waited {
		t.Errorf("routing events %+v", e.rec.last(t).RoutingEvents)
	}

	// A next start later than the queue wait times the request out.
	rt.QueueWaitMillis = 100
	e = newEnv(t, []upstream.Provider{paced("p", "openai-compatible", up.srv.URL+"/v1", 5000, 0)}, []routing.Route{rt})
	e.post("/v1/chat/completions", chatHi)
	r := e.post("/v1/chat/completions", chatHi)
	if r.status != 429 || e.rec.last(t).ErrorKind != "route_queue_timeout" {
		t.Errorf("timeout %d %s %s", r.status, r.body, e.rec.last(t).ErrorKind)
	}
}

// Another target takes the request a paced credential cannot.
func TestPaceFailsOver(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{paced("a", "openai-compatible", up.srv.URL+"/v1", 60000, 0), paced("b", "openai-compatible", up.srv.URL+"/v1", 60000, 0)},
		[]routing.Route{newRoute("chat", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 0, 0))})
	for i, want := range []string{"a", "b"} {
		if r := e.post("/v1/chat/completions", chatHi); r.status != 200 || e.rec.last(t).Provider != want {
			t.Fatalf("request %d: %d %s %s", i, r.status, r.body, e.rec.last(t).Provider)
		}
	}
}

type failingPacer struct{}

func (failingPacer) PaceCredential(context.Context, uuid.UUID, string, time.Duration, time.Duration) (time.Duration, bool, error) {
	return 0, false, errors.New("database down")
}

func TestPaceUnavailable(t *testing.T) {
	up := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{paced("p", "openai-compatible", up.srv.URL+"/v1", 100, 0)},
		[]routing.Route{newRoute("chat", routing.StrategyPriority, target("p", "up-model", 0, 0))},
		func(o *Options) { o.CredentialPacer = failingPacer{} })
	if r := e.post("/v1/chat/completions", chatHi); r.status != 503 || e.rec.last(t).ErrorKind != "credential_concurrency_unavailable" {
		t.Errorf("%d %s %s", r.status, r.body, e.rec.last(t).ErrorKind)
	}
}

// Each model call of a web search loop, and each call of the vendor's
// search API, waits for the credential's pace.
func TestPaceSearchLoop(t *testing.T) {
	var model, search atomic.Int64
	var last atomic.Int64
	gap := func(at *atomic.Int64, min time.Duration) bool {
		now := time.Now().UnixNano()
		prev := at.Swap(now)
		return prev == 0 || time.Duration(now-prev) >= min
	}
	var tooSoon atomic.Bool
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Path == "/v1/tools/search" {
			if !gap(&search, 150*time.Millisecond) {
				tooSoon.Store(true)
			}
			writeBody(w, 200, `{"results":[{"url":"https://source.example/1","title":"One"}]}`)
			return
		}
		if !gap(&model, 250*time.Millisecond) {
			tooSoon.Store(true)
		}
		last.Add(1)
		if !strings.Contains(string(body), `"role":"tool"`) {
			writeBody(w, 200, `{"id":"d1","model":"ds","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"q\"}"}},{"id":"c2","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"r\"}"}}]}}]}`)
			return
		}
		writeBody(w, 200, `{"id":"d2","model":"ds","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"见 [ref_1]。"}}]}`)
	})
	p := paced("ds", "deepseek", up.srv.URL+"/v1", 300, 200)
	rt := newRoute("web", routing.StrategyPriority, target("ds", "up-model", 0, 0))
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt})
	searchPrice(e)
	start := time.Now()
	r := e.post("/v1/chat/completions", searchChat)
	if r.status != 200 || last.Load() != 2 {
		t.Fatalf("status %d calls %d: %s", r.status, last.Load(), r.body)
	}
	// Two model calls 300ms apart, two searches 200ms apart.
	if d := time.Since(start); d < 280*time.Millisecond || tooSoon.Load() {
		t.Errorf("the loop was not paced: %v, too soon %v", d, tooSoon.Load())
	}
}

func TestLocalPacer(t *testing.T) {
	var p localPacer
	id := uuid.NewV7()
	if w, ok, _ := p.PaceCredential(t.Context(), id, upstream.PaceModel, time.Second, 0); !ok || w != 0 {
		t.Fatalf("first %v %v", w, ok)
	}
	if w, ok, _ := p.PaceCredential(t.Context(), id, upstream.PaceModel, time.Second, 0); ok || w <= 0 {
		t.Errorf("second without waiting %v %v", w, ok)
	}
	if w, ok, _ := p.PaceCredential(t.Context(), id, upstream.PaceModel, time.Second, 2*time.Second); !ok || w <= 900*time.Millisecond {
		t.Errorf("second waiting %v %v", w, ok)
	}
	// Kinds pace apart.
	if _, ok, _ := p.PaceCredential(t.Context(), id, upstream.PaceSearch, time.Second, 0); !ok {
		t.Error("search paced with the model")
	}
	for range 1100 {
		_, _, _ = p.PaceCredential(t.Context(), uuid.NewV7(), upstream.PaceModel, time.Nanosecond, 0)
	}
	time.Sleep(time.Millisecond)
	_, _, _ = p.PaceCredential(t.Context(), uuid.NewV7(), upstream.PaceModel, time.Nanosecond, 0)
	if len(p.next) > 1024 {
		t.Errorf("past starts kept: %d", len(p.next))
	}
}

// A client that leaves while its request waits for the pace ends it.
func TestPaceCanceled(t *testing.T) {
	var p localPacer
	g := &Gateway{pacer: &p}
	cred := &upstream.Credential{ID: uuid.NewV7(), MinIntervalMillis: 10000}
	c := inference.Candidate{Cred: cred}
	if _, ok, err := g.pace(t.Context(), c, upstream.PaceModel, time.Minute); !ok || err != nil {
		t.Fatal(ok, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, ok, err := g.pace(ctx, c, upstream.PaceModel, time.Minute); ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("canceled wait %v %v", ok, err)
	}
}

// A target skipped because it is paced does not hide how the target that
// took the request answered it.
func TestPacedSkipKeepsRejection(t *testing.T) {
	first := newFake(t, openAIUpstream)
	second := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"error":{"message":"bad parameter","type":"invalid_request_error"}}`)
	})
	rt := newRoute("chat", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))
	rt.QueueLimit, rt.QueueWaitMillis = 4, 100
	e := newEnv(t, []upstream.Provider{
		paced("a", "openai-compatible", first.srv.URL+"/v1", 60000, 0),
		newProvider("b", "openai-compatible", map[string]string{"openai": second.srv.URL + "/v1"}),
	}, []routing.Route{rt})
	if r := e.post("/v1/chat/completions", chatHi); r.status != 200 {
		t.Fatalf("first %d %s", r.status, r.body)
	}
	r := e.post("/v1/chat/completions", chatHi)
	if rec := e.rec.last(t); r.status != 400 || rec.ErrorKind != "invalid_request" || second.calls.Load() != 1 {
		t.Errorf("second %d %s %q", r.status, r.body, rec.ErrorKind)
	}
}
