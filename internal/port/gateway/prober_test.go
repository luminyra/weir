package gateway

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// switchable answers like openAIUpstream, with a models list, while ok
// holds, and 401 otherwise.
func switchable(ok *atomic.Bool, models *atomic.Int32) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, r *http.Request, body []byte) {
		if !ok.Load() {
			writeBody(w, 401, `{"error":{"message":"invalid api key","type":"invalid_request_error"}}`)
			return
		}
		if r.URL.Path == "/v1/models" {
			models.Add(1)
			if r.Method != http.MethodGet || r.Header.Get("Authorization") == "" {
				writeBody(w, 400, `{}`)
				return
			}
			writeBody(w, 200, `{"object":"list","data":[]}`)
			return
		}
		openAIUpstream(w, r, body)
	}
}

type recovered struct {
	mu      sync.Mutex
	names   []string
	targets []string
}

func (r *recovered) recover(_ context.Context, p upstream.Provider) (bool, error) {
	r.mu.Lock()
	r.names = append(r.names, p.Name)
	r.mu.Unlock()
	return true, nil
}

func (r *recovered) clear(_ context.Context, target string) error {
	r.mu.Lock()
	r.targets = append(r.targets, target)
	r.mu.Unlock()
	return nil
}

func TestProberRecoversDisabledProvider(t *testing.T) {
	var ok atomic.Bool
	var models atomic.Int32
	up := newFake(t, switchable(&ok, &models))
	auto := newProvider("auto", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	auto.Disabled, auto.DisabledBy = true, upstream.DisabledAuto
	byHand := newProvider("hand", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	byHand.Disabled, byHand.DisabledBy = true, upstream.DisabledAdmin
	optedOut := newProvider("quiet", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	optedOut.Disabled, optedOut.DisabledBy, optedOut.NoProbe = true, upstream.DisabledAuto, true
	e := newEnv(t, []upstream.Provider{auto, byHand, optedOut}, nil)
	rec := &recovered{}
	p := e.gw.NewProber(ProberOptions{MinBackoff: time.Minute, MaxBackoff: 3 * time.Minute, Recover: rec.recover})

	p.Round(t.Context()) // starts the backoff
	if up.calls.Load() != 0 {
		t.Fatalf("probed before the first backoff: %d", up.calls.Load())
	}
	e.clock.advance(time.Minute)
	p.Round(t.Context()) // fails: 401
	if up.calls.Load() != 1 || len(rec.names) != 0 {
		t.Fatalf("calls %d, recovered %v", up.calls.Load(), rec.names)
	}
	ok.Store(true)
	e.clock.advance(time.Minute)
	p.Round(t.Context()) // backoff doubled to 2m: not yet
	if up.calls.Load() != 1 {
		t.Fatalf("probed during the backoff: %d", up.calls.Load())
	}
	e.clock.advance(time.Minute)
	p.Round(t.Context())
	if len(rec.names) != 1 || rec.names[0] != "auto" || models.Load() != 1 {
		t.Fatalf("recovered %v, models %d", rec.names, models.Load())
	}
	if len(p.waits) != 0 { // the others were never due
		t.Errorf("waits %v", p.waits)
	}
}

func TestProberClearsLocalDisable(t *testing.T) {
	var ok atomic.Bool
	var models atomic.Int32
	up := newFake(t, switchable(&ok, &models))
	pa := newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{pa}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 401 {
		t.Fatalf("status %d", r.status)
	}
	<-e.dis.ch
	ok.Store(true)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 503 {
		t.Fatalf("disabled provider served: %d", r.status)
	}
	p := e.gw.NewProber(ProberOptions{MinBackoff: time.Second})
	p.Round(t.Context())
	e.clock.advance(time.Second)
	p.Round(t.Context())
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Fatalf("recovered provider: %d %s", r.status, r.body)
	}
}

func TestProberEndsCooldown(t *testing.T) {
	var forbidden atomic.Bool
	forbidden.Store(true)
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if forbidden.Load() {
			writeBody(w, 403, `{"error":{"message":"region not allowed","type":"permission_error"}}`)
			return
		}
		openAIUpstream(w, r, body)
	})
	limited := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 429, `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
	})
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": limited.srv.URL + "/v1"}),
	}, []routing.Route{
		newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0)),
		newRoute("n", routing.StrategyPriority, target("b", "up-model", 0, 0)),
	})
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "n"))
	forbidden.Store(false)
	rec := &recovered{}
	p := e.gw.NewProber(ProberOptions{MinBackoff: time.Second, Clear: rec.clear})
	p.Round(t.Context())
	e.clock.advance(time.Second)
	p.Round(t.Context())
	if len(rec.targets) != 1 || rec.targets[0] != "a|up-model|"+e.data.Providers[0].ID.String() {
		t.Fatalf("cleared %v", rec.targets)
	}
	if limited.calls.Load() != 1 {
		t.Errorf("rate limited target probed: %d calls", limited.calls.Load())
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Errorf("after the probe: %d", r.status)
	}
	// A cleared cooldown from another instance ends it here too.
	e.gw.ApplyCooldowns(upstream.Cooldown{Target: "b|up-model|" + e.data.Providers[1].ID.String(), Clear: true})
	if e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "n")); limited.calls.Load() != 2 {
		t.Errorf("shared clear ignored: %d calls", limited.calls.Load())
	}
}

func TestProberGeneratesWithoutModelsList(t *testing.T) {
	var ok atomic.Bool
	var generated atomic.Int32
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Path == "/v1/chat/completions" && !isStream(body) {
			generated.Add(1)
		}
		switch {
		case r.URL.Path == "/v1/models":
			writeBody(w, 404, `{"error":{"message":"no such path"}}`)
		case !ok.Load():
			writeBody(w, 401, `{"error":{"message":"bad key"}}`)
		default:
			openAIUpstream(w, r, body)
		}
	})
	pa := newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	pa.Disabled, pa.DisabledBy = true, upstream.DisabledAuto
	orphan := newProvider("o", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	orphan.Disabled, orphan.DisabledBy = true, upstream.DisabledAuto
	e := newEnv(t, []upstream.Provider{pa, orphan}, []routing.Route{newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))})
	ok.Store(true)
	rec := &recovered{}
	p := e.gw.NewProber(ProberOptions{MinBackoff: time.Second, Recover: rec.recover})
	p.Round(t.Context())
	e.clock.advance(time.Second)
	p.Round(t.Context())
	if len(rec.names) != 1 || rec.names[0] != "a" {
		t.Fatalf("recovered %v", rec.names)
	}
	if generated.Load() != 1 {
		t.Errorf("%d generation probes", generated.Load())
	}
}

func TestProberRun(t *testing.T) {
	e := newEnv(t, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- e.gw.NewProber(ProberOptions{Interval: time.Millisecond}).Run(ctx) }()
	time.Sleep(5 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestProberLease(t *testing.T) {
	e := newEnv(t, nil, nil)
	var held atomic.Bool
	var fail atomic.Bool
	var claims, releases atomic.Int32
	var ttl atomic.Int64
	p := e.gw.NewProber(ProberOptions{Interval: time.Millisecond,
		Lease: func(_ context.Context, d time.Duration) (bool, error) {
			claims.Add(1)
			ttl.Store(int64(d))
			if fail.Load() {
				return false, fmt.Errorf("database down")
			}
			return held.Load(), nil
		},
		Release: func(context.Context) error { releases.Add(1); return fmt.Errorf("gone") },
	})
	p.waits["x"] = &wait{}
	if p.lead(t.Context(), false) || len(p.waits) != 0 {
		t.Error("led without the lease, or kept its backoffs")
	}
	held.Store(true)
	if !p.lead(t.Context(), false) || time.Duration(ttl.Load()) != 3*time.Millisecond {
		t.Errorf("not led with the lease, ttl %v", time.Duration(ttl.Load()))
	}
	fail.Store(true)
	if p.lead(t.Context(), true) {
		t.Error("led when the lease cannot be claimed")
	}
	fail.Store(false)

	// Run releases the lease it holds when it stops.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- p.Run(ctx) }()
	for claims.Load() < 6 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil || releases.Load() != 1 {
		t.Errorf("run %v, releases %d", err, releases.Load())
	}
	if !e.gw.NewProber(ProberOptions{}).lead(t.Context(), false) {
		t.Error("a prober without a lease does not probe")
	}
}
