package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// losingSlots grants every credential a lease and loses the lease of the
// one named lose after the delay, as a lost heartbeat does.
type losingSlots struct {
	lose  uuid.UUID
	after time.Duration
	mu    sync.Mutex
	held  int
}

func (s *losingSlots) HoldCredential(ctx context.Context, id uuid.UUID, _ time.Time) (context.Context, func(), error) {
	ctx, cancel := context.WithCancelCause(ctx)
	if id == s.lose {
		time.AfterFunc(s.after, func() { cancel(inference.ErrSlotLost) })
	}
	s.mu.Lock()
	s.held++
	s.mu.Unlock()
	return ctx, func() { cancel(nil) }, nil
}

func (s *losingSlots) CredentialLoads(context.Context, []uuid.UUID) (map[uuid.UUID]inference.CredentialLoad, error) {
	return nil, nil
}

// capped is a provider whose one credential has a concurrency limit, so
// its calls hold a lease.
func capped(name, base string, pace int) upstream.Provider {
	p := paced(name, "openai-compatible", base, pace, 0)
	p.Credentials[0].MaxConcurrency = 1
	return p
}

// A lease lost while waiting for a paced credential's next start skips
// that credential for the next target instead of failing the request.
func TestSlotLostWhilePacedFailsOver(t *testing.T) {
	up := newFake(t, openAIUpstream)
	a, b := capped("a", up.srv.URL+"/v1", 2000), capped("b", up.srv.URL+"/v1", 0)
	rt := newRoute("chat", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 0, 0))
	rt.QueueLimit, rt.QueueWaitMillis = 4, 5000
	slots := &losingSlots{lose: a.Credentials[0].ID, after: 300 * time.Millisecond}
	e := newEnv(t, []upstream.Provider{a, b}, []routing.Route{rt}, func(o *Options) { o.CredentialSlots = slots })
	if r := e.post("/v1/chat/completions", chatHi); r.status != 200 {
		t.Fatalf("first %d %s", r.status, r.body)
	}
	// a is paced for two seconds now; its lease is lost while waiting.
	r := e.post("/v1/chat/completions", chatHi)
	rec := e.rec.last(t)
	if r.status != 200 || rec.Provider != "b" {
		t.Fatalf("failover %d %s %+v", r.status, r.body, rec)
	}
	skipped := false
	for _, ev := range rec.RoutingEvents {
		skipped = skipped || (ev.Action == "skip" && ev.Reason == "credential_concurrency_unavailable" && ev.Provider == "a")
	}
	if !skipped {
		t.Errorf("routing events %+v", rec.RoutingEvents)
	}
}

// A lease lost mid-stream ends the stream as credential_lease_lost and
// does not count against the provider's health.
func TestSlotLostMidStream(t *testing.T) {
	release := make(chan struct{})
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{"role":"assistant","content":"hel"},"finish_reason":null}]}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	p := capped("p", up.srv.URL+"/v1", 0)
	slots := &losingSlots{lose: p.Credentials[0].ID, after: 200 * time.Millisecond}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("chat", routing.StrategyPriority, target("p", "up-model", 0, 0))},
		func(o *Options) { o.CredentialSlots = slots })
	r := e.post("/v1/chat/completions", strings.Replace(chatHi, `"messages"`, `"stream":true,"messages"`, 1))
	if r.status != 200 || !strings.Contains(r.body, "hel") {
		t.Fatalf("stream %d %s", r.status, r.body)
	}
	if kind := e.rec.last(t).ErrorKind; kind != "credential_lease_lost" {
		t.Errorf("error kind %q", kind)
	}
}
