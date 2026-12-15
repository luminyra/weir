package gateway

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestNestedRouteFailover(t *testing.T) {
	overloaded := func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	}
	a := newFake(t, overloaded)
	b := newFake(t, openAIUpstream)
	c := newFake(t, openAIUpstream)
	inner := newRoute("pool", routing.StrategyPriority, target("a", "up-model", 10, 0), target("b", "up-model", 1, 0))
	outer := newRoute("m", routing.StrategyPriority, routing.Target{Route: "pool", Priority: 10}, target("c", "up-model", 1, 0))
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "anthropic", map[string]string{"anthropic": a.srv.URL}),
		newProvider("b", "openai-compatible", map[string]string{"openai": b.srv.URL + "/v1"}),
		newProvider("c", "openai-compatible", map[string]string{"openai": c.srv.URL + "/v1"}),
	}, []routing.Route{outer, inner})

	// The inner route is the outer's first choice; within it a fails over
	// to b before the outer route moves on to c.
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Route != "m" || rec.Provider != "b" || rec.UpstreamModel != "up-model" || rec.Attempts != 2 {
		t.Errorf("record = %+v", rec)
	}
	if c.calls.Load() != 0 {
		t.Errorf("c called %d times", c.calls.Load())
	}
	b.setHandler(overloaded)
	e.clock.advance(time.Minute)
	r = e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if rec := e.rec.last(t); r.status != 200 || rec.Provider != "c" || rec.Route != "m" {
		t.Errorf("status %d, record %+v", r.status, rec)
	}

	list, ok := e.gw.RouteStatus("m")
	if !ok || len(list) != 3 || !slices.Equal(list[0].Via, []string{"pool"}) || list[2].Provider != "c" || list[2].Via != nil {
		t.Errorf("status %+v", list)
	}
	// The inner route still serves on its own.
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "pool"))
	if rec := e.rec.last(t); rec.Route != "pool" {
		t.Errorf("record = %+v", rec)
	}
}

func TestNestedRouteWeightedMembers(t *testing.T) {
	a := newFake(t, openAIUpstream)
	b := newFake(t, openAIUpstream)
	c := newFake(t, openAIUpstream)
	inner := newRoute("pool", routing.StrategyWeighted, target("a", "up-model", 0, 1), target("b", "up-model", 0, 1))
	outer := newRoute("m", routing.StrategyWeighted, routing.Target{Route: "pool", Weight: 1}, target("c", "up-model", 0, 1))
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": a.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": b.srv.URL + "/v1"}),
		newProvider("c", "openai-compatible", map[string]string{"openai": c.srv.URL + "/v1"}),
	}, []routing.Route{outer, inner}, func(o *Options) { o.rnd = rand.IntN })
	for range 40 {
		if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
			t.Fatalf("status %d", r.status)
		}
	}
	// The nested route is one member, weighed once against c.
	pool, other := a.calls.Load()+b.calls.Load(), c.calls.Load()
	if pool == 0 || other == 0 || a.calls.Load() == 0 || b.calls.Load() == 0 {
		t.Errorf("a %d, b %d, c %d", a.calls.Load(), b.calls.Load(), other)
	}
}

func TestNestedRouteProblems(t *testing.T) {
	up := newFake(t, openAIUpstream)
	x := newRoute("x", routing.StrategyPriority, routing.Target{Route: "y"}, target("p", "up-model", 0, 0))
	y := newRoute("y", routing.StrategyPriority, routing.Target{Route: "x"})
	emb := newRoute("e", routing.StrategyPriority, routing.Target{Route: "x"})
	emb.Kind = routing.KindEmbedding
	e := newEnv(t, []upstream.Provider{newProvider("p", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{x, y, emb})
	problems := strings.Join(e.gw.State().Problems, "\n")
	for _, want := range []string{"route x: ", "route y: ", "route e: "} {
		if !strings.Contains(problems, want) {
			t.Errorf("problems %q lack %q", problems, want)
		}
	}
	// x keeps its provider target.
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "x")); r.status != 200 {
		t.Errorf("status %d: %s", r.status, r.body)
	}
}
