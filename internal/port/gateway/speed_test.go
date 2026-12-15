package gateway

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestFastestStrategy(t *testing.T) {
	slow := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		time.Sleep(60 * time.Millisecond)
		openAIUpstream(w, r, body)
	})
	quick := newFake(t, openAIUpstream)
	rt := newRoute("m", routing.StrategyFastest, target("slow", "up-model", 5, 0), target("quick", "up-model", 0, 0))
	e := newEnv(t, []upstream.Provider{
		newProvider("slow", "openai-compatible", map[string]string{"openai": slow.srv.URL + "/v1"}),
		newProvider("quick", "openai-compatible", map[string]string{"openai": quick.srv.URL + "/v1"}),
	}, []routing.Route{rt}, func(o *Options) { o.now = time.Now })
	for range 2 { // each is measured once, in order
		if r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m")); r.status != 200 {
			t.Fatalf("status %d", r.status)
		}
	}
	if slow.calls.Load() != 1 || quick.calls.Load() != 1 {
		t.Fatalf("calls slow %d, quick %d", slow.calls.Load(), quick.calls.Load())
	}
	for range 5 {
		e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	}
	if slow.calls.Load() != 1 || quick.calls.Load() != 6 {
		t.Errorf("calls slow %d, quick %d", slow.calls.Load(), quick.calls.Load())
	}
	list, ok := e.gw.RouteStatus("m")
	if !ok || len(list) != 2 || list[0].Samples != 1 || list[1].Samples != 6 || *list[0].TTFTMillis < 50 || !list[1].Available {
		t.Errorf("status %+v %d", list, *list[0].TTFTMillis)
	}
	if _, ok := e.gw.RouteStatus("nope"); ok {
		t.Error("status of no route")
	}
}
