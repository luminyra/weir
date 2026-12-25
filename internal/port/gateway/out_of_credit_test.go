package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// unpaidUpstream refuses one model with a 402 until it is paid for, as a
// vendor does that bills its models one by one, and serves the others.
func unpaidUpstream(t *testing.T, paid *atomic.Bool) *fake {
	return newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if !paid.Load() && strings.Contains(string(body), `"dear"`) {
			writeBody(w, 402, `{"error":{"message":"postpaid billing is not enabled","type":"permission_error","code":"401008"}}`)
			return
		}
		openAIUpstream(w, r, body)
	})
}

func TestOutOfCredit(t *testing.T) {
	var paid atomic.Bool
	up := unpaidUpstream(t, &paid)
	type told struct{ provider, credential, model, reason string }
	alerts := make(chan told, 4)
	store := &cooldownStore{ch: make(chan struct{}, 4)}
	providers := []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})}
	routes := []routing.Route{
		newRoute("dear", routing.StrategyPriority, target("a", "dear", 0, 0)),
		newRoute("cheap", routing.StrategyPriority, target("a", "up-model", 0, 0)),
	}
	e := newEnv(t, providers, routes, func(o *Options) {
		o.Cooldowns = store
		o.OutOfCredit = func(_ context.Context, provider, credential, model, reason string) {
			alerts <- told{provider, credential, model, reason}
		}
	})

	// The vendor refuses once; after that weir answers the same itself.
	for i := range 3 {
		r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "dear"))
		if r.status != 402 || r.header.Get("Retry-After") != "" {
			t.Fatalf("request %d: status %d, Retry-After %q: %s", i, r.status, r.header.Get("Retry-After"), r.body)
		}
		if rec := e.rec.last(t); rec.Status != 402 || rec.ErrorKind != inference.OutOfCredit {
			t.Errorf("request %d: record %+v", i, rec)
		}
	}
	if n := up.calls.Load(); n != 1 {
		t.Errorf("the vendor was asked %d times", n)
	}
	select {
	case got := <-alerts:
		if want := (told{"a", upstream.DefaultCredential, "dear", "postpaid billing is not enabled"}); got != want {
			t.Errorf("told %+v, want %+v", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told")
	}

	// The credential is not turned off: it still serves its other models.
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "cheap")); r.status != 200 {
		t.Errorf("other model: %d %s", r.status, r.body)
	}
	if len(e.dis.creds) != 0 || len(e.dis.ids) != 0 {
		t.Errorf("disabled credentials %v, providers %v", e.dis.creds, e.dis.ids)
	}

	// Another instance hears why, and answers the same without asking.
	<-store.ch
	other := newEnv(t, providers, routes)
	c := store.got[0]
	c.Until = other.clock.now().Add(time.Minute)
	other.gw.ApplyCooldowns(c)
	before := up.calls.Load()
	if r := other.post("/v1/chat/completions", fmt.Sprintf(chatBody, "dear")); r.status != 402 || up.calls.Load() != before {
		t.Errorf("other instance: status %d, %d calls", r.status, up.calls.Load()-before)
	}

	// Once the account is paid for, a probe brings the model back.
	p := e.gw.NewProber(ProberOptions{MinBackoff: time.Second, MaxBackoff: time.Second})
	p.Round(t.Context())
	e.clock.advance(time.Second)
	p.Round(t.Context())
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "dear")); r.status != 402 {
		t.Errorf("still unpaid: %d", r.status)
	}
	paid.Store(true)
	e.clock.advance(time.Second)
	p.Round(t.Context())
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "dear")); r.status != 200 {
		t.Errorf("paid for: %d %s", r.status, r.body)
	}
}

func TestOutOfCreditFailsOver(t *testing.T) {
	var paid atomic.Bool
	poor, rich := unpaidUpstream(t, &paid), newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": poor.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": rich.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "dear", 10, 0), target("b", "up-model", 1, 0))})
	for range 2 {
		if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
	}
	if poor.calls.Load() != 1 || rich.calls.Load() != 2 {
		t.Errorf("calls %d %d", poor.calls.Load(), rich.calls.Load())
	}
	// With the other rate limited, a wait can help: it is no 402.
	e.gw.ApplyCooldowns(upstream.Cooldown{Target: "b|up-model", Until: e.clock.now().Add(20 * time.Second), RateLimit: true})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 503 || r.header.Get("Retry-After") != "20" {
		t.Errorf("status %d, Retry-After %q", r.status, r.header.Get("Retry-After"))
	}
}
