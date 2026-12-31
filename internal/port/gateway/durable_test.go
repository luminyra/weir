package gateway

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// recorderLedger is a Ledger that records what it closes where env looks
// for records.
type recorderLedger struct{ rec Recorder }

func (l recorderLedger) Open(context.Context, usage.Record) error { return nil }
func (l recorderLedger) Close(_ context.Context, u usage.Record) error {
	l.rec.Record(u)
	return nil
}

// lingerEnv is a gateway for an application that charges for its usage,
// whose answers are read on for a while when their client leaves.
func lingerEnv(t *testing.T, timeout time.Duration, limit int, handle func(http.ResponseWriter, *http.Request, []byte), configure ...func(*Options)) *env {
	t.Helper()
	e := openAIEnv(t, handle, append([]func(*Options){func(o *Options) {
		o.Ledger, o.LingerTimeout, o.LingerLimit = recorderLedger{o.Recorder}, timeout, limit
	}}, configure...)...)
	e.keys.durable = true
	return e
}

// A provider that was never sent the request bills nothing for it.
func TestNothingSentCostsNothing(t *testing.T) {
	t.Parallel()
	silent, err := net.Listen("tcp", "127.0.0.1:0") // accepts, and never shakes hands
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	for _, durable := range []bool{false, true} {
		tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{SweepInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tracker.Close() }()
		e := newEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": "https://" + silent.Addr().String() + "/v1"})},
			[]routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))},
			func(o *Options) {
				o.Ledger, o.LingerTimeout, o.Budget = recorderLedger{o.Recorder}, 5*time.Second, tracker
			})
		e.keys.durable = durable
		subject := spend.Subject(spend.SubjectKey, e.keyRec.ID)
		e.setBudget(spend.Budget{Subject: subject, Limits: []spend.Limit{{Window: "month", Max: toll.Dollar}}})
		began := time.Now()
		e.leave("/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), "word", 200*time.Millisecond)
		rec := e.recorded(1)
		if rec.CostStatus != usage.CostExact || rec.Cost != 0 || rec.InputTokens != 0 || rec.Status != 499 {
			t.Errorf("durable %v: %+v", durable, rec)
		}
		if d := time.Since(began); d > 2*time.Second {
			t.Errorf("durable %v: ended after %s", durable, d)
		}
		time.Sleep(50 * time.Millisecond) // the budget settles after the record
		if s, err := tracker.Spent(t.Context(), subject, budget.Month); err != nil || s.Spent != 0 || s.Reserved != 0 {
			t.Errorf("durable %v: budget %+v %v", durable, s, err)
		}
	}
}

// thinks streams a word, thinks without a sign for a while and then ends
// with the usage of what it thought.
func thinks(d time.Duration) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, r *http.Request, body []byte) {
		const used = `"usage":{"prompt_tokens":10,"completion_tokens":2005,"total_tokens":2015,"completion_tokens_details":{"reasoning_tokens":2000}}`
		wait := func() bool {
			select {
			case <-time.After(d):
				return true
			case <-r.Context().Done():
				return false
			}
		}
		if !isStream(body) {
			if wait() {
				writeBody(w, 200, `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"word"},"finish_reason":"stop"}],`+used+`}`)
			}
			return
		}
		writeSSE(w, strings.TrimSpace(fmt.Sprintf(chunk, "word")))
		if wait() {
			_, _ = io.WriteString(w, `data: {"id":"c1","model":"up-model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n"+
				`data: {"id":"c1","model":"up-model","choices":[],`+used+"}\n\ndata: [DONE]\n\n")
		}
	}
}

// A client that leaves pays for what the provider did unseen, as long as
// the provider tells in time.
func TestAnswersAreReadOnForTheirUsage(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		durable      bool
		linger, last time.Duration
		body         string
		status       usage.CostStatus
		output       int64
	}{
		"stream":          {true, 5 * time.Second, 300 * time.Millisecond, chatStream, usage.CostExact, 2005},
		"at once":         {true, 5 * time.Second, 500 * time.Millisecond, chatBody, usage.CostExact, 2005},
		"too slow":        {true, 200 * time.Millisecond, 10 * time.Second, chatStream, usage.CostEstimated, 1},
		"off":             {true, 0, 10 * time.Second, chatStream, usage.CostEstimated, 1},
		"another app":     {false, 5 * time.Second, 10 * time.Second, chatStream, usage.CostEstimated, 1},
		"too slow, whole": {true, 100 * time.Millisecond, 10 * time.Second, chatBody, usage.CostEstimated, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := lingerEnv(t, tt.linger, 0, thinks(tt.last))
			e.keys.durable = tt.durable
			began := time.Now()
			e.leave("/v1/chat/completions", fmt.Sprintf(tt.body, "chat"), "word", 200*time.Millisecond)
			rec := e.recorded(1)
			if rec.CostStatus != tt.status || rec.OutputTokens != tt.output || rec.Status != 499 || rec.ErrorKind != "canceled" {
				t.Errorf("record %+v", rec)
			}
			if d := time.Since(began); d > 3*time.Second {
				t.Errorf("ended after %s", d)
			}
		})
	}
}

// A provider that breaks off while weir reads on alone is asked nothing
// more, and what it sent is estimated.
func TestNoFailoverForAClientThatLeft(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	asked := make(chan struct{}, 8)
	e := lingerEnv(t, 5*time.Second, 0, func(http.ResponseWriter, *http.Request, []byte) {
		calls.Add(1)
		asked <- struct{}{}
		time.Sleep(400 * time.Millisecond)
		panic(http.ErrAbortHandler)
	})
	e.leaveAsked("/v1/chat/completions", fmt.Sprintf(chatBody, "chat"), asked)
	if rec := e.recorded(1); rec.CostStatus != usage.CostEstimated || rec.InputTokens == 0 || rec.Status != 499 || calls.Load() != 1 {
		t.Errorf("after %d calls: %+v", calls.Load(), rec)
	}
}

// Leaving frees nothing sooner than staying: the answers read on are
// limited for an application, and keep the slots of their caller.
func TestReadingOnIsLimited(t *testing.T) {
	t.Parallel()
	slots := &callerSlots{}
	e := lingerEnv(t, 2*time.Second, 2, thinks(time.Minute), func(o *Options) { o.CallerSlots = slots })
	k := e.keyRec
	k.MaxConcurrency = 100
	e.setKey(k)
	began := time.Now()
	for range 5 {
		e.leave("/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), "word", 5*time.Second)
	}
	e.recorded(3)
	time.Sleep(200 * time.Millisecond)
	e.rec.mu.Lock()
	ended := len(e.rec.recs)
	e.rec.mu.Unlock()
	if ended != 3 || slots.held.Load() != 2 {
		t.Errorf("%d ended and %d slots are held after %s", ended, slots.held.Load(), time.Since(began))
	}
	e.recorded(5)
	time.Sleep(50 * time.Millisecond)
	if d := time.Since(began); d > 4*time.Second || slots.held.Load() != 0 {
		t.Errorf("%d slots are held after %s", slots.held.Load(), d)
	}
}

// Weir stops reading on when it shuts down.
func TestStopLingering(t *testing.T) {
	e := lingerEnv(t, time.Minute, 0, thinks(time.Minute))
	e.leave("/v1/chat/completions", fmt.Sprintf(chatStream, "chat"), "word", 5*time.Second)
	time.Sleep(100 * time.Millisecond)
	e.gw.StopLingering()
	if rec := e.recorded(1); rec.CostStatus != usage.CostEstimated {
		t.Errorf("record %+v", rec)
	}
}

type callerSlots struct{ held atomic.Int32 }

func (s *callerSlots) HoldCaller(ctx context.Context, _ *inference.Principal) (context.Context, func(), string, error) {
	s.held.Add(1)
	return ctx, func() { s.held.Add(-1) }, "", nil
}

// An estimate that misses reasoning weir knows of says so.
func TestCostMayBeLow(t *testing.T) {
	const asks = `{"model":"chat","stream":true,"reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`
	for name, tt := range map[string]struct {
		body string
		low  bool
	}{"asked to reason": {asks, true}, "not asked": {fmt.Sprintf(chatStream, "chat"), false}} {
		e := lingerEnv(t, 0, 0, thinks(time.Minute))
		e.leave("/v1/chat/completions", tt.body, "word", 5*time.Second)
		if rec := e.recorded(1); rec.CostStatus != usage.CostEstimated || rec.CostMayBeLow != tt.low {
			t.Errorf("%s: %+v", name, rec)
		}
	}
	// The provider's count has the reasoning in it.
	e := lingerEnv(t, 5*time.Second, 0, thinks(100*time.Millisecond))
	e.leave("/v1/chat/completions", asks, "word", 5*time.Second)
	if rec := e.recorded(1); rec.CostStatus != usage.CostExact || rec.CostMayBeLow {
		t.Errorf("read on: %+v", rec)
	}
}

// An application that charges for its usage may not use what has no full
// price, budgets or not.
func TestDurableUsageNeedsAPrice(t *testing.T) {
	const in, out = toll.InputTokens, toll.OutputTokens
	for name, tt := range map[string]struct {
		durable bool
		rates   map[toll.Meter]toll.Rate
		status  int
	}{
		"no price":              {true, nil, 403},
		"no output price":       {true, map[toll.Meter]toll.Rate{in: toll.DollarPerMillion}, 403},
		"a full price":          {true, map[toll.Meter]toll.Rate{in: toll.DollarPerMillion, out: toll.DollarPerMillion}, 200},
		"a free model":          {true, map[toll.Meter]toll.Rate{in: 0, out: 0}, 200},
		"another app, no price": {false, nil, 200},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			e := lingerEnv(t, 0, 0, func(w http.ResponseWriter, r *http.Request, body []byte) {
				calls.Add(1)
				openAIUpstream(w, r, body)
			})
			e.keys.durable = tt.durable
			e.prices.SetModels(nil)
			if tt.rates != nil {
				e.prices.SetModels([]routing.Model{{Name: "up-model", Price: &toll.Price{Rates: tt.rates}}})
			}
			r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "chat"))
			rec := e.recorded(1)
			if r.status != tt.status || calls.Load() != int32(tt.status/200%2) {
				t.Fatalf("%d after %d calls: %s", r.status, calls.Load(), r.body)
			}
			if tt.status == 403 && (rec.ErrorKind != "unpriced" || !strings.Contains(r.body, "charges for its usage") || !strings.Contains(r.body, "price")) {
				t.Errorf("%s: %+v", r.body, rec)
			}
		})
	}
}

// A price without cache rates charges cached tokens as other input.
func TestDurableUsageChargesCachedTokens(t *testing.T) {
	e := lingerEnv(t, 0, 0, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"prompt_tokens_details":{"cached_tokens":900}}}`)
	})
	e.post("/v1/chat/completions", `{"model":"chat","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`)
	if rec := e.recorded(1); rec.CostStatus != usage.CostEstimated || rec.Cost != 1000*3000+10*15000 || rec.CacheReadTokens != 900 || rec.CostMayBeLow {
		t.Errorf("record %+v", rec)
	}
}

// What bills by the second or the character is refused when only tokens
// have a price and the answer has no room for their count.
func TestDurableAudioNeedsAPrice(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w, `data: {"type":"speech.audio.done","usage":{"input_tokens":10,"output_tokens":20}}`)
	})
	l := newLedger()
	close(l.goOn)
	e := durableEnv(t, "openai-compatible", "openai", up.srv.URL+"/v1", l)
	price := func(meters ...toll.Meter) {
		rates := map[toll.Meter]toll.Rate{}
		for _, m := range meters {
			rates[m] = toll.DollarPerMillion
		}
		e.prices.SetModels([]routing.Model{{Name: "up-model", Price: &toll.Price{Rates: rates}}})
	}
	const bare, events = `{"model":"tts","input":"hello","voice":"a"}`, `{"model":"tts","input":"hello","voice":"a","stream_format":"sse"}`
	price(toll.InputTokens, toll.AudioOutputTokens)
	if r := e.post("/v1/audio/speech", bare); r.status != 403 {
		t.Errorf("bare audio %d %s", r.status, r.body)
	}
	if r := e.post("/v1/audio/speech", events); r.status != 200 {
		t.Errorf("events %d %s", r.status, r.body)
	}
	if u := <-l.closed; u.Cost != 30*1000 || u.CostStatus != usage.CostExact {
		t.Errorf("by the token %+v", u)
	}
	price(toll.InputCharacters)
	if r := e.post("/v1/audio/speech", events); r.status != 200 {
		t.Errorf("events %d %s", r.status, r.body)
	}
	if u := <-l.closed; u.Cost != 5*1000 || u.CostStatus != usage.CostExact {
		t.Errorf("by the character %+v", u)
	}
}

// What ends one choice or image does not hold back the others, and what is
// not of the answer passes.
func TestHeldEvents(t *testing.T) {
	const pass, hold = "pass", "hold"
	for name, events := range map[string][][2]string{
		"gemini": {{`{"candidates":[{"index":0},{"index":1}]}`, pass}, {`{"candidates":[{"index":0,"finishReason":"STOP"}]}`, hold},
			{`{"candidates":[{"index":1}]}`, pass}, {`{"candidates":[{"index":0}]}`, hold}},
		"filters first": {{`{"choices":[],"prompt_filter_results":[]}`, pass}, {`{"choices":[{"index":0}]}`, pass},
			{`{"choices":[{"index":0,"finish_reason":"stop"}]}`, hold}, {`{"choices":[],"usage":{}}`, hold}, {`[DONE]`, hold}, {`{"choices":[{"index":1}]}`, hold}},
		"images": {{`{"type":"image_generation.partial_image"}`, pass}, {`{"type":"image_generation.completed"}`, hold}, {`{"type":"image_generation.partial_image"}`, pass}},
	} {
		h := &heldAnswer{ResponseWriter: httptest.NewRecorder()}
		for _, e := range events {
			if got := h.ended || h.holds([]byte("data: "+e[0]+"\n\n")); got != (e[1] == hold) {
				t.Errorf("%s: %s: held %v", name, e[0], got)
			}
		}
		if h.holds([]byte(": ping\n\n")) {
			t.Errorf("%s: held a comment", name)
		}
	}
}

// One finished choice does not hold the others back.
func TestChoicesAreHeldApart(t *testing.T) {
	choice := func(i int, text, finish string) string {
		return fmt.Sprintf(`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":%d,"delta":{"content":"%s"},"finish_reason":%s}]}`, i, text, finish)
	}
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w, choice(0, "one", "null"), choice(1, "two", "null"), choice(0, "", `"stop"`), choice(1, "three", "null"), choice(1, "", `"length"`),
			`data: {"id":"c1","model":"up-model","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, `data: [DONE]`)
	})
	l := newLedger()
	e := durableEnv(t, "openai-compatible", "openai", up.srv.URL+"/v1", l)
	got, end := e.send("/v1/chat/completions", fmt.Sprintf(chatStream, "chat"))
	<-l.closed
	time.Sleep(50 * time.Millisecond)
	if early := got(); !strings.Contains(early, "three") || strings.Contains(early, `"stop"`) || strings.Contains(early, `"length"`) {
		t.Errorf("before the usage is stored: %s", early)
	}
	close(l.goOn)
	if status, all, err := end(); status != 200 || err != nil || !strings.Contains(all, `"stop"`) || !strings.Contains(all, `"length"`) || !strings.HasSuffix(all, "[DONE]\n\n") {
		t.Errorf("%d %v %s", status, err, all)
	}
}

// Every answer names the trace weir recorded, whatever the client sent.
func TestTraceIDHeader(t *testing.T) {
	e := openAIEnv(t, openAIUpstream, func(o *Options) { o.TracerProvider = sdktrace.NewTracerProvider() })
	for _, path := range []string{"/v1/chat/completions", "/v1/embeddings", "/v1/audio/speech", "/v1/images/generations"} {
		r := e.do(http.MethodPost, path, fmt.Sprintf(chatBody, "chat"), map[string]string{
			"Authorization": "Bearer " + e.key, "traceparent": "not a trace"})
		if rec := e.rec.last(t); len(rec.TraceID) != 32 || r.header.Get("X-Weir-Trace-Id") != rec.TraceID {
			t.Errorf("%s: %q, recorded %q", path, r.header.Get("X-Weir-Trace-Id"), rec.TraceID)
		}
	}
}

// events is a CredentialSlots and a Ledger that notes the order of calls.
type events struct {
	recorderLedger
	ch chan string
}

func (l events) Open(_ context.Context, u usage.Record) error {
	l.ch <- "open " + u.Provider + "/" + u.UpstreamModel
	return nil
}

func (l events) HoldCredential(ctx context.Context, _ uuid.UUID, _ time.Time) (context.Context, func(), error) {
	l.ch <- "slot"
	return ctx, func() {}, nil
}

func (l events) CredentialLoads(context.Context, []uuid.UUID) (map[uuid.UUID]inference.CredentialLoad, error) {
	return nil, nil
}

// A slow database must not keep a credential's slots from others.
func TestUsageOpensBeforeACredentialIsHeld(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := capped("oa", up.srv.URL+"/v1", 0)
	l := events{ch: make(chan string, 10)}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))}, func(o *Options) {
		l.rec = o.Recorder
		o.Ledger, o.CredentialSlots = l, l
	})
	e.keys.durable = true
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "chat")); r.status != 200 {
		t.Fatal(r.body)
	}
	if got := []string{<-l.ch, <-l.ch}; !slices.Equal(got, []string{"open oa/up-model", "slot"}) {
		t.Errorf("order %q", got)
	}
	if len(l.ch) != 0 {
		t.Errorf("then %q", <-l.ch)
	}
}

// Weir reads a search loop's call under way to its end, and starts none
// for a client that left.
func TestSearchLoopEndsWithItsClient(t *testing.T) {
	asked := make(chan struct{}, 8)
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		asked <- struct{}{}
		time.Sleep(300 * time.Millisecond)
		writeBody(w, 200, kimiCall)
	})
	e := newEnv(t, []upstream.Provider{newProvider("kimi", "moonshot", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{newRoute("web", routing.StrategyPriority, target("kimi", "up-model", 0, 0))}, func(o *Options) {
			o.Ledger, o.LingerTimeout = recorderLedger{o.Recorder}, 5*time.Second
		})
	e.keys.durable = true
	e.leave("/v1/chat/completions", searchChat, "word", 5*time.Second)
	if rec := e.recorded(1); rec.ErrorKind != "unpriced" || up.calls.Load() != 0 {
		t.Fatalf("no price for searches: %+v", rec)
	}
	searchPrice(e)
	e.leaveAsked("/v1/chat/completions", searchChat, asked)
	if rec := e.recorded(2); up.calls.Load() != 1 || rec.InputTokens != 100000 || rec.OutputTokens != 2000 || rec.CostStatus != usage.CostExact || rec.Status != 499 {
		t.Errorf("after %d calls: %+v", up.calls.Load(), rec)
	}
}
