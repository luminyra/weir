package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// ledger is a Ledger whose Close waits to be let go.
type ledger struct {
	opened, closed    chan usage.Record
	goOn              chan struct{}
	openErr, closeErr error
}

func newLedger() *ledger {
	return &ledger{opened: make(chan usage.Record, 10), closed: make(chan usage.Record, 10), goOn: make(chan struct{})}
}

func (l *ledger) Open(_ context.Context, u usage.Record) error { l.opened <- u; return l.openErr }

func (l *ledger) Close(_ context.Context, u usage.Record) error {
	l.closed <- u
	<-l.goOn
	return l.closeErr
}

// durableEnv is a gateway for an application that charges for its usage.
func durableEnv(t *testing.T, preset, dialect, base string, l *ledger) *env {
	t.Helper()
	e := newEnv(t, []upstream.Provider{newProvider("p", preset, map[string]string{dialect: base})},
		[]routing.Route{newRoute("chat", routing.StrategyPriority, target("p", "up-model", 0, 0)),
			{Name: "tts", Kind: routing.KindSpeech, Strategy: routing.StrategyPriority, Targets: []routing.Target{target("p", "up-model", 0, 0)}}},
		func(o *Options) { o.Ledger = l })
	e.keys.durable = true
	return e
}

// send returns what a request got so far, as it comes, and what it ends
// with.
func (e *env) send(path, body string) (got func() string, end func() (int, string, error)) {
	req, _ := http.NewRequestWithContext(e.t.Context(), http.MethodPost, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.key)
	var read atomic.Pointer[string]
	read.Store(new(string))
	type result struct {
		status int
		err    error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- result{0, err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var all bytes.Buffer
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			all.Write(buf[:n])
			s := all.String()
			read.Store(&s)
			if err != nil {
				if err == io.EOF {
					err = nil
				}
				done <- result{resp.StatusCode, err}
				return
			}
		}
	}()
	return func() string { return *read.Load() }, func() (int, string, error) {
		r := <-done
		return r.status, *read.Load(), r.err
	}
}

// The client gets the text of a stream as it comes, but never the event
// that ends it before its usage is stored.
func TestDurableUsage(t *testing.T) {
	openAI, anthropic, gemini := newFake(t, openAIUpstream), newFake(t, anthropicUpstream), newFake(t, geminiUpstream)
	for name, tt := range map[string]struct {
		preset, dialect, base, path, body string
		early                             string // what comes before the usage is stored
		late                              []string
	}{
		"chat":           {"openai-compatible", "openai", openAI.srv.URL + "/v1", "/v1/chat/completions", fmt.Sprintf(chatBody, "chat"), "", []string{"hello from openai"}},
		"chat stream":    {"openai-compatible", "openai", openAI.srv.URL + "/v1", "/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), "hello ", []string{`"finish_reason":"stop"`, "[DONE]"}},
		"messages":       {"anthropic", "anthropic", anthropic.srv.URL, "/v1/messages", fmt.Sprintf(messagesSSE, "chat"), "hello stream", []string{"end_turn", "message_stop"}},
		"responses":      {"anthropic", "anthropic", anthropic.srv.URL, "/v1/responses", `{"model":"chat","input":"hi","stream":true}`, "hello stream", []string{"response.completed"}},
		"gemini":         {"anthropic", "anthropic", anthropic.srv.URL, "/v1beta/models/chat:streamGenerateContent?alt=sse", geminiBody, "hello stream", []string{"finishReason"}},
		"gemini at once": {"gemini", "gemini", gemini.srv.URL, "/v1beta/models/chat:streamGenerateContent?alt=sse", geminiBody, "", []string{"finishReason"}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLedger()
			e := durableEnv(t, tt.preset, tt.dialect, tt.base, l)
			got, end := e.send(tt.path, tt.body)
			if u := <-l.opened; u.CostStatus != usage.CostPending || u.Status != 0 || u.Attempts != 1 {
				t.Errorf("opened %+v", u)
			}
			u := <-l.closed
			if u.CostStatus != usage.CostExact || u.Cost == 0 || u.Status != 200 {
				t.Errorf("closed %+v", u)
			}
			time.Sleep(50 * time.Millisecond)
			early := got()
			if tt.early == "" && early != "" || !strings.Contains(early, tt.early) {
				t.Errorf("before the usage is stored: %q", early)
			}
			for _, late := range tt.late {
				if strings.Contains(early, late) {
					t.Errorf("%q came before the usage was stored", late)
				}
			}
			close(l.goOn)
			status, all, err := end()
			for _, late := range tt.late {
				if status != 200 || err != nil || !strings.Contains(all, late) {
					t.Errorf("%d %v without %q: %s", status, err, late, all)
				}
			}
			if len(e.rec.recs) != 0 {
				t.Errorf("recorded twice: %+v", e.rec.recs)
			}
		})
	}
}

// The answer is the same with and without the option.
func TestDurableAnswersAreTheSame(t *testing.T) {
	up := newFake(t, openAIUpstream)
	for _, body := range []string{fmt.Sprintf(chatBody, "chat"), fmt.Sprintf(chatStream, "chat"), `{"model":"none","messages":[]}`} {
		var bodies []string
		for _, durable := range []bool{false, true} {
			l := newLedger()
			close(l.goOn)
			e := durableEnv(t, "openai-compatible", "openai", up.srv.URL+"/v1", l)
			e.keys.durable = durable
			r := e.post("/v1/chat/completions", body)
			bodies = append(bodies, fmt.Sprint(r.status, r.header.Get("Content-Type"), r.body))
			refused := r.status != 200
			if len(l.closed) == 1 != (durable && !refused) || len(e.rec.recs) == 1 != (!durable || refused) {
				t.Errorf("durable %v: %d in the ledger, %d recorded", durable, len(l.closed), len(e.rec.recs))
			}
		}
		if bodies[0] != bodies[1] {
			t.Errorf("without:\n%s\nwith:\n%s", bodies[0], bodies[1])
		}
	}
}

// Without a database no provider is called, and none of its answers ends
// as if it were whole.
func TestDurableUsageUnavailable(t *testing.T) {
	down := errors.New("database down")
	var calls atomic.Int32
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "/audio/speech") {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "sound")
			return
		}
		openAIUpstream(w, r, body)
	})
	for name, tt := range map[string]struct {
		path, body        string
		openErr, closeErr error
		status            int
		cut               bool
		calls             int32
	}{
		"not opened":        {"/v1/chat/completions", fmt.Sprintf(chatBody, "chat"), down, nil, 503, false, 0},
		"not closed":        {"/v1/chat/completions", fmt.Sprintf(chatBody, "chat"), nil, down, 503, false, 1},
		"stream not closed": {"/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), nil, down, 200, true, 1},
		"audio not closed":  {"/v1/audio/speech", `{"model":"tts","input":"hi","voice":"a"}`, nil, down, 200, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			calls.Store(0)
			l := newLedger()
			l.openErr, l.closeErr = tt.openErr, tt.closeErr
			close(l.goOn)
			e := durableEnv(t, "openai-compatible", "openai", up.srv.URL+"/v1", l)
			e.prices.SetModels([]routing.Model{{Name: "up-model", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
				toll.InputTokens: 1, toll.OutputTokens: 1, toll.InputCharacters: 1}}}})
			_, end := e.send(tt.path, tt.body)
			status, body, err := end()
			if status != tt.status || (err != nil) != tt.cut || calls.Load() != tt.calls || strings.Contains(body, "[DONE]") || strings.Contains(body, "hello from") {
				t.Errorf("%d %v after %d calls: %s", status, err, calls.Load(), body)
			}
			// The writer behind the ledger keeps trying.
			if rec := e.recorded(1); rec.ErrorKind != "usage_unavailable" || rec.Status != tt.status {
				t.Errorf("recorded %+v", rec)
			}
		})
	}
}

// Events are held whole wherever the writes split them.
func TestHeldAnswerSplits(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		whole := strings.ReplaceAll("event: a\ndata: {\"type\":\"x\",\"delta\":\"finish\"}\n\n: ping\n\ndata: {\"type\":\"y\"}\n\ndata: {\"type\":\"message_stop\"}\n\ndata: after\n\n", "\n", nl)
		before, _, _ := strings.Cut(whole, `data: {"type":"message_stop"}`)
		for size := range len(whole) {
			rec := httptest.NewRecorder()
			h := &heldAnswer{ResponseWriter: rec}
			h.Header().Set("Content-Type", "text/event-stream")
			for part := range slices.Chunk([]byte(whole), size+1) {
				if n, err := h.Write(part); n != len(part) || err != nil {
					t.Fatal(n, err)
				}
			}
			if rec.Body.String() != before {
				t.Fatalf("in %d: sent %q", size+1, rec.Body)
			}
			if h.release(); rec.Body.String() != whole {
				t.Fatalf("in %d: released %q", size+1, rec.Body)
			}
		}
	}
}
