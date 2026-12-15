package gateway

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A response that breaks off before anything reaches the client leaves
// the client untouched: a stream fails over to another target, and a
// whole response that cannot be read gets weir's own 502.
func TestRelayFailsBeforeFirstByte(t *testing.T) {
	broken := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"not\": json"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // cut the connection
	})
	good := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("bad", "openai-compatible", map[string]string{"openai": broken.srv.URL + "/v1"}),
		newProvider("good", "openai-compatible", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{newRoute("m", routing.StrategyPriority, target("bad", "x", 2, 0), target("good", "y", 1, 0))})

	good.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, http.StatusOK, "{") })
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status < 500 || !strings.Contains(r.body, "cannot be read") {
		t.Fatalf("whole response: status %d: %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Status != r.status || rec.Attempts != 2 || rec.Provider != "good" || rec.ErrorKind != "upstream_response" {
		t.Errorf("record = %+v", rec)
	}

	// The client has seen none of the stream: another target answers it.
	good.setHandler(openAIUpstream)
	e.clock.advance(time.Hour) // past the outlier ejection of both
	r = e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m"))
	if r.status != http.StatusOK || !strings.Contains(r.body, "[DONE]") {
		t.Fatalf("stream: status %d: %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Status != http.StatusOK || rec.Provider != "good" || rec.Attempts != 2 || rec.ErrorKind != "" {
		t.Errorf("stream record = %+v", rec)
	}
}
