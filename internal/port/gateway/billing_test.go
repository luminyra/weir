package gateway

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

const chunk = `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{"content":"%s"},"finish_reason":null}]}` + "\n\n"

// halfway streams 400 bytes of text, then waits until the client leaves
// or, with breaks, breaks the connection.
func halfway(breaks bool) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, chunk, strings.Repeat("word ", 80))
		w.(http.Flusher).Flush()
		if breaks {
			panic(http.ErrAbortHandler)
		}
		<-r.Context().Done()
	}
}

// leave sends a request and goes away once the answer has shown the text
// until, or after wait when it does not.
func (e *env) leave(path, body, until string, wait time.Duration) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), wait)
	defer cancel()
	e.leaveWith(ctx, cancel, path, body, until)
}

// leaveAsked is leave by a client that goes once the provider was asked,
// which takes a busy machine longer than any wait worth having.
func (e *env) leaveAsked(path, body string, asked <-chan struct{}) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), 10*time.Second)
	defer cancel()
	go func() {
		select {
		case <-asked:
			cancel()
		case <-ctx.Done():
		}
	}()
	e.leaveWith(ctx, cancel, path, body, "never")
}

func (e *env) leaveWith(ctx context.Context, cancel context.CancelFunc, path, body, until string) {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.key)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		for lines := bufio.NewScanner(resp.Body); lines.Scan() && !strings.Contains(lines.Text(), until); {
		}
		cancel()
		_ = resp.Body.Close()
	}
}

// recorded waits for the next usage record.
func (e *env) recorded(n int) usage.Record {
	e.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		e.rec.mu.Lock()
		got := len(e.rec.recs)
		e.rec.mu.Unlock()
		if got >= n {
			break
		}
	}
	return e.rec.last(e.t)
}

func openAIEnv(t *testing.T, handle func(http.ResponseWriter, *http.Request, []byte), configure ...func(*Options)) *env {
	t.Helper()
	up := newFake(t, handle)
	return newEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))}, configure...)
}

func TestInterruptedStreamsAreCharged(t *testing.T) {
	for name, tt := range map[string]struct {
		breaks bool
		path   string
		body   string
		kind   string
	}{
		"client leaves":             {false, "/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), "canceled"},
		"provider breaks":           {true, "/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), "stream"},
		"client leaves, translated": {false, "/v1/messages", fmt.Sprintf(messagesSSE, "chat"), "canceled"},
	} {
		t.Run(name, func(t *testing.T) {
			tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{SweepInterval: -1})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tracker.Close() }()
			e := openAIEnv(t, halfway(tt.breaks), func(o *Options) { o.Budget = tracker })
			subject := spend.Subject(spend.SubjectKey, e.keyRec.ID)
			e.setBudget(spend.Budget{Subject: subject, Limits: []spend.Limit{{Window: "month", Max: toll.Dollar}}})
			if tt.breaks { // this client stays to the end
				e.post(tt.path, tt.body)
			} else {
				e.leave(tt.path, tt.body, "word", 5*time.Second)
			}
			rec := e.recorded(1)
			if rec.OutputTokens != 100 || rec.InputTokens == 0 || rec.CostStatus != usage.CostEstimated || rec.ErrorKind != tt.kind {
				t.Fatalf("record %+v", rec)
			}
			if want := toll.Amount(rec.InputTokens*3000 + 100*15000); rec.Cost != want {
				t.Errorf("cost %s, want %s", rec.Cost, want)
			}
			s, err := tracker.Spent(t.Context(), subject, budget.Month)
			if err != nil || s.Spent != rec.Cost || s.Reserved != 0 {
				t.Errorf("budget %+v %v", s, err)
			}
		})
	}
}

// The provider's own count wins once it is there, also when the client is
// gone by then.
func TestExactUsageWins(t *testing.T) {
	e := openAIEnv(t, openAIUpstream)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "chat")); r.status != 200 {
		t.Fatal(r.body)
	}
	if rec := e.recorded(1); rec.CostStatus != usage.CostExact || rec.OutputTokens != 5 {
		t.Errorf("whole stream %+v", rec)
	}
	e = openAIEnv(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		writeSSE(w, strings.TrimSpace(fmt.Sprintf(chunk, strings.Repeat("word ", 80))),
			`data: {"id":"c1","model":"up-model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: {"id":"c1","model":"up-model","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":70}}`)
		<-r.Context().Done()
	})
	e.leave("/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), `"completion_tokens"`, 5*time.Second)
	if rec := e.recorded(1); rec.CostStatus != usage.CostExact || rec.OutputTokens != 70 || rec.InputTokens != 10 {
		t.Errorf("usage before the client left %+v", rec)
	}
}

// A provider that counts nothing leaves the tokens to weir, and a client
// that leaves before the answer pays for its input.
func TestEstimatesWithoutUsage(t *testing.T) {
	body := `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"` +
		strings.Repeat("word ", 80) + `"},"finish_reason":"stop"}]}`
	e := openAIEnv(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, body) })
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "chat"))
	if rec := e.recorded(1); rec.CostStatus != usage.CostEstimated || rec.OutputTokens != 100 || rec.InputTokens == 0 {
		t.Errorf("no usage %+v", rec)
	}
	asked := make(chan struct{}, 1)
	e = openAIEnv(t, func(_ http.ResponseWriter, r *http.Request, _ []byte) { asked <- struct{}{}; <-r.Context().Done() })
	e.leaveAsked("/v1/chat/completions", fmt.Sprintf(chatBody, "chat"), asked)
	if rec := e.recorded(1); rec.CostStatus != usage.CostEstimated || rec.OutputTokens != 0 || rec.Cost == 0 || rec.Status != 499 {
		t.Errorf("left before the answer %+v", rec)
	}
}

func TestCostStatusOfFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		handle func(http.ResponseWriter, *http.Request, []byte)
		want   usage.CostStatus
	}{
		"refused by the provider": {func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			writeBody(w, 400, `{"error":{"message":"no","type":"invalid_request_error"}}`)
		}, usage.CostExact},
		"no answer": {func(http.ResponseWriter, *http.Request, []byte) { panic(http.ErrAbortHandler) }, usage.CostUnknown},
		"unreadable answer": {func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			writeBody(w, 200, `not json`)
		}, usage.CostUnknown},
		"an error in place of the stream": {func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			writeSSE(w, `data: {"error":{"message":"overloaded","type":"server_error"}}`)
		}, usage.CostExact},
	} {
		t.Run(name, func(t *testing.T) {
			e := openAIEnv(t, tt.handle)
			body := chatBody
			if strings.Contains(name, "stream") {
				body = chatStream
			}
			e.post("/v1/chat/completions", fmt.Sprintf(body, "chat"))
			if rec := e.recorded(1); rec.CostStatus != tt.want || rec.Cost != 0 {
				t.Errorf("record %+v", rec)
			}
		})
	}
	e := openAIEnv(t, openAIUpstream)
	e.prices.SetModels(nil)
	e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "chat"))
	if rec := e.recorded(1); rec.CostStatus != usage.CostUnknown || !rec.Unpriced {
		t.Errorf("no price %+v", rec)
	}
}
