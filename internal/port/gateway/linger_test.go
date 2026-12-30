package gateway

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/toll"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// asked is a stream for an end user, the answer to which ends soon when it
// asks to reason and never otherwise.
func asked(user string, reason bool) string {
	effort := ""
	if reason {
		effort = `"reasoning_effort":"high",`
	}
	return fmt.Sprintf(`{"model":"chat","stream":true,%s"user":%q,"messages":[{"role":"user","content":"hi"}]}`, effort, user)
}

func thinksIfAsked(w http.ResponseWriter, r *http.Request, body []byte) {
	d := time.Minute
	if bytes.Contains(body, []byte("reasoning_effort")) {
		d = 200 * time.Millisecond
	}
	thinks(d)(w, r, body)
}

func (e *env) leaveAll(n int, body string) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { e.leave("/v1/chat/completions", body, "word", 5*time.Second) })
	}
	wg.Wait()
}

// ended waits for n records and a little for more, and returns them.
func (e *env) ended(n int) []usage.Record {
	e.t.Helper()
	e.recorded(n)
	time.Sleep(100 * time.Millisecond)
	e.rec.mu.Lock()
	defer e.rec.mu.Unlock()
	return append([]usage.Record(nil), e.rec.recs...)
}

// One user who leaves many slow answers takes none of the places in which
// weir reads on for the others, and admins hear of it.
func TestOneUserCannotTakeAllPlaces(t *testing.T) {
	for name, endUsers := range map[string]bool{"end users": true, "keys": false} {
		t.Run(name, func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
			if err != nil {
				t.Fatal(err)
			}
			var logs syncBuffer
			e := lingerEnv(t, 20*time.Second, 0, thinksIfAsked, func(o *Options) {
				o.Metrics, o.Logger = m, slog.New(slog.NewTextHandler(&logs, nil))
			})
			k := e.keyRec
			k.EndUsers = endUsers
			e.setKey(k)
			e.leaveAll(100, asked("filler", false))
			if n := len(e.ended(95)); n != 95 {
				t.Fatalf("%d of 100 ended, not 95", n)
			}
			if !endUsers {
				e.key, k = e.newKey(e.member.ID, false)
				e.setKey(k)
			}
			e.leave("/v1/chat/completions", asked("another", true), "word", 5*time.Second)
			if rec := e.recorded(96); rec.CostStatus != usage.CostExact || rec.OutputTokens != 2005 {
				t.Errorf("another user's %+v", rec)
			}
			if out := logs.String(); strings.Count(out, "is not read on") != 1 || !strings.Contains(out, "limit=user") || strings.Contains(out, "filler") {
				t.Errorf("logged %s", out)
			}
			var rm metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &rm); err != nil {
				t.Fatal(err)
			}
			refused := int64(0)
			for _, sm := range rm.ScopeMetrics {
				for _, md := range sm.Metrics {
					if md.Name == "weir.linger.refused" {
						for _, p := range md.Data.(metricdata.Sum[int64]).DataPoints {
							if v, _ := p.Attributes.Value("limit"); v.AsString() == "user" {
								refused += p.Value
							}
						}
					}
				}
			}
			if refused != 95 {
				t.Errorf("counted %d", refused)
			}
			e.gw.StopLingering()
			e.ended(101)
		})
	}
}

// An application's answers read on hold at most half of a credential's
// slots, which other applications may wait for.
func TestReadingOnLeavesSlotsOfACredential(t *testing.T) {
	up := newFake(t, thinks(time.Minute))
	p := capped("oa", up.srv.URL+"/v1", 0)
	p.Credentials[0].MaxConcurrency = 6
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))}, func(o *Options) {
		o.Ledger, o.LingerTimeout, o.CredentialSlots = recorderLedger{o.Recorder}, 20*time.Second, &losingSlots{}
	})
	e.keys.durable = true
	k := e.keyRec
	k.EndUsers = true
	e.setKey(k)
	for i := range 6 {
		e.leave("/v1/chat/completions", asked(fmt.Sprint("u", i), false), "word", 5*time.Second)
	}
	if n := len(e.ended(3)); n != 3 {
		t.Errorf("%d of 6 ended, not 3", n)
	}
	e.gw.StopLingering()
	e.ended(6)
}

// reasoners is a catalog whose models all reason.
type reasoners struct{}

func (reasoners) Lookup(string) (routes.ModelInfo, bool) {
	return routes.ModelInfo{Reasoning: true}, true
}

func allReason(o *inference.RouterOptions) { o.Catalog = reasoners{} }

// piece is an event of a fake provider's stream, and how long it waits
// before it.
type piece struct {
	after time.Duration
	event string
}

// plays streams pieces and goes silent until its client leaves.
func plays(pieces []piece) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_ = http.NewResponseController(w).Flush()
		for _, p := range pieces {
			select {
			case <-time.After(p.after):
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, p.event)
			_ = http.NewResponseController(w).Flush()
		}
		<-r.Context().Done()
	}
}

func repeat(n int, after time.Duration, event string) (out []piece) {
	for range n {
		out = append(out, piece{after, event})
	}
	return out
}

const (
	chatOpens   = `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}` + "\n\n"
	claudeOpens = "event: message_start\n" + `data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"up-model","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"
	claudeThink = "event: content_block_start\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}` + "\n\n"
	claudeDone  = "event: content_block_stop\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n"
	respOpens   = "event: response.created\n" + `data: {"type":"response.created","sequence_number":0,"response":{"id":"r","object":"response","created_at":1,"status":"in_progress","model":"up-model","output":[]}}` + "\n\n"
	respThinks  = "event: response.output_item.added\n" + `data: {"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"rs","type":"reasoning","summary":[]}}` + "\n\n"
)

func claudeThought(bytes int) string {
	return "event: content_block_delta\n" + fmt.Sprintf(`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":%q}}`, strings.Repeat("w", bytes)) + "\n\n"
}

// What weir does not read on costs what the model reasoned unseen, by the
// time it was seen to, and nothing for a request that waited, was told not
// to reason or was writing.
func TestUnseenReasoningIsGuessed(t *testing.T) {
	t.Parallel()
	const (
		openAI, claude, responses, gemini = "/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1beta/models/chat:streamGenerateContent?alt=sse"

		chat   = `{"model":"chat","stream":true,%s"messages":[{"role":"user","content":"hi"}]}`
		whole  = `{"model":"chat",%s"messages":[{"role":"user","content":"hi"}]}`
		msgs   = `{"model":"chat","max_tokens":20000,"stream":true,%s"messages":[{"role":"user","content":"hi"}]}`
		resp   = `{"model":"chat","stream":true,%s"input":"hi"}`
		google = `{%s"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`

		high     = `"reasoning_effort":"high",`
		thinking = `"thinking":{"type":"enabled","budget_tokens":10000},`
	)
	word := fmt.Sprintf(chunk, "word")
	opens := []piece{{0, chatOpens}}
	for name, tt := range map[string]struct {
		path, body, more string
		up               string
		plays            []piece
		least, most      int64
		low              bool
	}{
		"reasons":               {openAI, chat, high, "", opens, 130, 220, true},
		"known to reason":       {openAI, chat, "", "", opens, 130, 220, true},
		"up to its limit":       {openAI, chat, high + `"max_tokens":50,`, "", opens, 50, 50, true},
		"Responses reasons":     {responses, resp, "", "openai", []piece{{0, respOpens}, {0, respThinks}}, 130, 220, true},
		"Claude reasons unseen": {claude, msgs, thinking, "anthropic", []piece{{0, claudeOpens}, {0, claudeThink}}, 130, 220, true},

		// What is shown of the reasoning is part of the guess.
		"Claude shows more": {claude, msgs, thinking, "anthropic", append([]piece{{0, claudeOpens}, {0, claudeThink}}, repeat(10, 50*time.Millisecond, claudeThought(200))...), 500, 501, true},
		"Claude shows less": {claude, msgs, thinking, "anthropic", append([]piece{{0, claudeOpens}, {0, claudeThink}}, repeat(10, 50*time.Millisecond, claudeThought(20))...), 130, 220, true},

		"effort none":               {openAI, chat, `"reasoning_effort":"none",`, "", opens, 0, 0, false},
		"effort none, whole":        {openAI, whole, `"reasoning_effort":"none",`, "", nil, 0, 0, false},
		"OpenRouter's switch":       {openAI, chat, `"reasoning":{"enabled":false},`, "", opens, 0, 0, false},
		"Zhipu's switch":            {openAI, chat, `"thinking":{"type":"disabled"},`, "", opens, 0, 0, false},
		"Qwen's switch":             {openAI, chat, `"enable_thinking":false,`, "", opens, 0, 0, false},
		"vLLM's switch":             {openAI, chat, `"chat_template_kwargs":{"enable_thinking":false},`, "", opens, 0, 0, false},
		"Responses, effort none":    {responses, resp, `"reasoning":{"effort":"none"},`, "openai", []piece{{0, respOpens}}, 0, 0, false},
		"Claude, thinking disabled": {claude, msgs, `"thinking":{"type":"disabled"},`, "", opens, 0, 0, false},
		"Gemini, budget 0":          {gemini, google, `"generationConfig":{"thinkingConfig":{"thinkingBudget":0}},`, "", opens, 0, 0, false},
		"Gemini, budget_0":          {gemini, google, `"generation_config":{"thinking_config":{"thinking_budget":0}},`, "", opens, 0, 0, false},

		// Waiting for the provider is not reasoning.
		"queued":           {openAI, chat, high, "", nil, 0, 0, true},
		"queued, whole":    {openAI, whole, high, "", nil, 0, 0, true},
		"accepted, queued": {responses, resp, `"reasoning":{"effort":"high"},`, "openai", []piece{{0, respOpens}}, 0, 0, true},

		// Nor are the pauses of writing.
		"bursts":                        {openAI, chat, high, "", append([]piece{{0, chatOpens}}, repeat(5, 700*time.Millisecond, word)...), 1, 80, true},
		"stalls":                        {openAI, chat, high, "", []piece{{0, word}}, 1, 1, true},
		"Claude, after what it thought": {claude, msgs, thinking, "anthropic", []piece{{0, claudeOpens}, {0, claudeThink}, {0, claudeThought(20)}, {0, claudeDone}}, 5, 5, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := playing(t, tt.up, tt.plays)
			e.leave(tt.path, fmt.Sprintf(tt.body, tt.more), "never", 1500*time.Millisecond)
			rec := e.recorded(1)
			if rec.OutputTokens < tt.least || rec.OutputTokens > tt.most || rec.CostStatus != usage.CostEstimated || rec.CostMayBeLow != tt.low {
				t.Errorf("record %+v", rec)
			}
			if want := toll.Amount(rec.InputTokens*3000 + rec.OutputTokens*15000); rec.Cost != want {
				t.Errorf("cost %s, want %s", rec.Cost, want)
			}
		})
	}
}

// playing is a gateway for a charging application, whose answers are never
// read on, over a provider of a preset that plays pieces.
func playing(t *testing.T, preset string, pieces []piece, configure ...func(*Options)) *env {
	t.Helper()
	up := newFake(t, plays(pieces))
	p := newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	switch preset {
	case "openai":
		p = newProvider("oa", preset, map[string]string{"openai": up.srv.URL + "/v1", "responses": up.srv.URL + "/v1"})
	case "anthropic":
		p = newProvider("oa", preset, map[string]string{"anthropic": up.srv.URL})
	}
	e := newRoutedEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))}, allReason,
		append([]func(*Options){func(o *Options) {
			o.Ledger = recorderLedger{o.Recorder}
			o.UnseenRate, o.UnseenLimit = 100, 10000
		}}, configure...)...)
	e.keys.durable = true
	return e
}

// Only an application that charges for its usage has reasoning guessed.
func TestAnotherAppsReasoningIsNotGuessed(t *testing.T) {
	t.Parallel()
	e := playing(t, "", []piece{{0, chatOpens}})
	e.keys.durable = false
	e.leave("/v1/chat/completions", asked("u", true), "never", 1200*time.Millisecond)
	if rec := e.recorded(1); rec.OutputTokens != 0 {
		t.Errorf("record %+v", rec)
	}
}

// One guess has a limit of its own, whatever limit the model has.
func TestGuessIsLimited(t *testing.T) {
	t.Parallel()
	e := playing(t, "", []piece{{0, chatOpens}}, func(o *Options) { o.UnseenLimit = 60 })
	e.leave("/v1/chat/completions", asked("u", true), "never", 1200*time.Millisecond)
	if rec := e.recorded(1); rec.OutputTokens != 60 {
		t.Errorf("record %+v", rec)
	}
}

// The guess goes by the speed the target was measured to write at, which
// counts no reasoning done before its first word.
func TestGuessGoesByTheMeasuredSpeed(t *testing.T) {
	t.Parallel()
	const end = `data: {"id":"c1","model":"up-model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n" +
		`data: {"id":"c1","model":"up-model","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":%d,"total_tokens":5030,"completion_tokens_details":{"reasoning_tokens":%d}}}` + "\n\ndata: [DONE]\n\n"
	for name, hidden := range map[string]int{"nothing hidden": 0, "reasoning hidden": 5000} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			whole := append([]piece{{0, chatOpens}}, repeat(10, 50*time.Millisecond, fmt.Sprintf(chunk, "word"))...)
			whole = append(whole, piece{0, fmt.Sprintf(end, 200+hidden, hidden)})
			var calls atomic.Int32
			up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
				if calls.Add(1) > 1 {
					plays([]piece{{0, chatOpens}})(w, r, body)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, p := range whole {
					time.Sleep(p.after)
					_, _ = io.WriteString(w, p.event)
					_ = http.NewResponseController(w).Flush()
				}
			})
			e := newRoutedEnv(t, []upstream.Provider{newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
				[]routing.Route{newRoute("chat", routing.StrategyPriority, target("oa", "up-model", 0, 0))}, allReason,
				func(o *Options) {
					o.Ledger, o.UnseenRate, o.UnseenLimit = recorderLedger{o.Recorder}, 1, 10000
				})
			e.keys.durable = true
			e.post("/v1/chat/completions", asked("u", true))
			e.recorded(1)
			// It wrote 200 tokens in half a second.
			e.leave("/v1/chat/completions", asked("u", true), "never", 1200*time.Millisecond)
			if rec := e.recorded(2); rec.OutputTokens < 300 || rec.OutputTokens > 700 {
				t.Errorf("record %+v", rec)
			}
		})
	}
}
