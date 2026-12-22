package gateway

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/safety"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func emailPolicy(name string, action safety.Action) safety.Policy {
	return safety.Policy{ID: uuid.NewV7(), Name: name, CheckRequest: true, CheckResponse: true, Detectors: map[string]safety.Action{safety.DetectEmail: action}}
}

// chatDeltas answers Chat Completions with text, streamed in the pieces.
func chatDeltas(pieces ...string) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, _ *http.Request, body []byte) {
		text, _ := json.Marshal(strings.Join(pieces, ""))
		if !isStream(body) {
			writeBody(w, 200, `{"id":"c1","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":`+string(text)+`},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
			return
		}
		var events []string
		for _, p := range pieces {
			d, _ := json.Marshal(p)
			events = append(events, `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{"content":`+string(d)+`},"finish_reason":null}]}`)
		}
		writeSSE(w, append(events,
			`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
			`data: [DONE]`)...)
	}
}

// guardedEnv serves route m from up under a policy of the route and, when
// it is not nil, one of the application.
func guardedEnv(t *testing.T, up *fake, route, application *safety.Policy, configure ...func(*Options)) *env {
	t.Helper()
	rt := newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))
	if route != nil {
		rt.SafetyPolicy = &route.ID
	}
	e := newEnv(t, []upstream.Provider{newProvider("a", "", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{rt}, configure...)
	for _, p := range []*safety.Policy{route, application} {
		if p != nil {
			e.data.Safety = append(e.data.Safety, *p)
		}
	}
	if application != nil {
		e.keys.policy = &application.ID
	}
	e.apply()
	return e
}

func TestSafetyRequest(t *testing.T) {
	var logs bytes.Buffer
	up := newFake(t, chatDeltas("fine"))
	mask := emailPolicy("masks", safety.ActionMask)
	e := guardedEnv(t, up, &mask, nil, func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logs, nil)) })
	const body = `{"model":"m","messages":[{"role":"system","content":"be kind"},{"role":"user","content":[{"type":"text","text":"I am jane@example.com"}]}]}`
	r := e.post("/v1/chat/completions", body)
	if r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if _, got := up.request(); dig(got, "messages", 1, "content", 0, "text") != "I am ****************" {
		t.Errorf("upstream got %v", got)
	}
	want := safety.Finding{Policy: "masks", Rule: "email", Stage: "request", Action: "mask", Count: 1}
	if rec := e.rec.last(t); len(rec.Safety) != 1 || rec.Safety[0] != want || rec.Status != 200 || rec.ErrorKind != "" {
		t.Errorf("recorded %+v", rec)
	}

	// The application's policy applies as well, and blocks first.
	block := emailPolicy("blocks", safety.ActionBlock)
	e = guardedEnv(t, up, &mask, &block, func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logs, nil)) })
	calls := up.calls.Load()
	r = e.post("/v1/chat/completions", body)
	if r.status != 400 || dig(r.json, "error", "code") != "content_blocked" || up.calls.Load() != calls {
		t.Errorf("%d %s", r.status, r.body)
	}
	rec := e.rec.last(t)
	if rec.Status != 400 || rec.ErrorKind != "content_blocked" || len(rec.Safety) != 2 || rec.Cost != 0 {
		t.Errorf("recorded %+v", rec)
	}
	for name, c := range map[string]struct{ path, body string }{
		"anthropic":  {"/v1/messages", `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"jane@example.com"}]}`},
		"responses":  {"/v1/responses", `{"model":"m","input":"jane@example.com"}`},
		"gemini":     {"/v1beta/models/m:generateContent", `{"contents":[{"parts":[{"text":"jane@example.com"}]}]}`},
		"count":      {"/v1/messages/count_tokens", `{"model":"m","messages":[{"role":"user","content":"jane@example.com"}]}`},
		"tool call":  {"/v1/chat/completions", `{"model":"m","messages":[{"role":"assistant","tool_calls":[{"id":"1","type":"function","function":{"name":"f","arguments":"{\"to\":\"jane@example.com\"}"}}]}]}`},
		"system":     {"/v1/messages", `{"model":"m","max_tokens":10,"system":"jane@example.com","messages":[{"role":"user","content":"hi"}]}`},
		"web search": {"/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"jane@example.com"}],"weir_web_search":{}}`},
	} {
		if r := e.post(c.path, c.body); r.status != 400 || !strings.Contains(r.body, "content policy") {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if up.calls.Load() != calls {
		t.Error("a blocked request reached the provider")
	}
	if strings.Contains(logs.String(), "jane") || !strings.Contains(logs.String(), "content policy matched") {
		t.Errorf("logs: %s", logs.String())
	}
}

func TestSafetyAnswer(t *testing.T) {
	up := newFake(t, chatDeltas("Ask jane", "@exam", "ple.com", " today."))
	mask := emailPolicy("masks", safety.ActionMask)
	e := guardedEnv(t, up, &mask, nil)
	const masked = "Ask **************** today."
	texts := map[string]func(map[string]any) any{
		"/v1/chat/completions":                   func(m map[string]any) any { return dig(m, "choices", 0, "message", "content") },
		"/v1/messages":                           func(m map[string]any) any { return dig(m, "content", 0, "text") },
		"/v1/responses":                          func(m map[string]any) any { return dig(m, "output", 0, "content", 0, "text") },
		"/v1beta/models/m:generateContent":       func(m map[string]any) any { return dig(m, "candidates", 0, "content", "parts", 0, "text") },
		"/v1beta/models/m:streamGenerateContent": nil,
	}
	for path, text := range texts {
		body := fmt.Sprintf(chatBody, "m")
		switch {
		case path == "/v1/messages":
			body = fmt.Sprintf(messagesBody, "m")
		case path == "/v1/responses":
			body = fmt.Sprintf(responsesBody, "m")
		case strings.HasPrefix(path, "/v1beta"):
			body = geminiBody
		}
		if text != nil {
			if r := e.post(path, body); r.status != 200 || text(r.json) != masked {
				t.Errorf("%s: %d %s", path, r.status, r.body)
			}
			body = strings.Replace(body, `{"model":"m"`, `{"model":"m","stream":true`, 1)
		}
		if path == "/v1beta/models/m:generateContent" {
			continue
		}
		r := e.post(path, body)
		if r.status != 200 || strings.Contains(r.body, "jane") || strings.Contains(r.body, "ple.com") || !strings.Contains(r.body, "****************") || !strings.Contains(r.body, "today.") {
			t.Errorf("%s stream: %d %s", path, r.status, r.body)
		}
		rec := e.rec.last(t)
		if rec.Status != 200 || rec.ErrorKind != "" || rec.InputTokens != 10 || rec.OutputTokens != 5 || len(rec.Safety) != 1 || rec.Safety[0].Stage != "response" || rec.Safety[0].Count != 1 {
			t.Errorf("%s recorded %+v", path, rec)
		}
	}
}

func TestSafetyBlocksAnswer(t *testing.T) {
	up := newFake(t, chatDeltas("Safe words first. ", "Then jane", "@exam", "ple.com", " and the rest."))
	block := emailPolicy("blocks", safety.ActionBlock)
	block.CheckRequest = false
	e := guardedEnv(t, up, nil, &block)
	r := e.post("/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"who is bob@example.com?"}]}`)
	if r.status != 400 || dig(r.json, "error", "code") != "content_blocked" || strings.Contains(r.body, "jane") {
		t.Errorf("%d %s", r.status, r.body)
	}
	rec := e.rec.last(t)
	if rec.Status != 400 || rec.ErrorKind != "content_blocked" || rec.OutputTokens != 5 || rec.Cost == 0 || len(rec.Safety) != 1 {
		t.Errorf("recorded %+v", rec)
	}
	for path, c := range map[string]struct{ body, ends string }{
		"/v1/chat/completions":                   {fmt.Sprintf(chatStream, "m"), `"code":"content_blocked"`},
		"/v1/messages":                           {fmt.Sprintf(messagesSSE, "m"), "event: error"},
		"/v1/responses":                          {`{"model":"m","stream":true,"input":"hi"}`, "event: response.failed"},
		"/v1beta/models/m:streamGenerateContent": {geminiBody, `"error"`},
	} {
		r := e.post(path, c.body)
		if r.status != 200 || !strings.Contains(r.body, "Safe words first. ") || !strings.Contains(r.body, c.ends) ||
			!strings.Contains(r.body, "a content policy blocks the answer") {
			t.Errorf("%s: %d %s", path, r.status, r.body)
		}
		for _, leak := range []string{"jane", "ple.com", "the rest"} {
			if strings.Contains(r.body, leak) {
				t.Errorf("%s leaks %q: %s", path, leak, r.body)
			}
		}
		rec := e.rec.last(t)
		// The provider had not said what it used: it is estimated.
		if rec.ErrorKind != "content_blocked" || rec.InputTokens == 0 || rec.OutputTokens == 0 || rec.Cost == 0 || len(rec.Safety) != 1 {
			t.Errorf("%s recorded %+v", path, rec)
		}
	}
	if !e.targetAvailable("m") {
		t.Error("blocking an answer took the target out")
	}
}

func (e *env) targetAvailable(route string) bool {
	list, ok := e.gw.RouteStatus(route)
	return ok && len(list) > 0 && list[0].Available
}

// Tool call arguments stream in pieces that split a match, also inside a
// JSON escape; they pass whole, checked as the JSON they are.
func TestSafetyStreamedArguments(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		delta := func(s string) string {
			return `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":` + s + `,"finish_reason":null}]}`
		}
		args := func(s string) string {
			b, _ := json.Marshal(s)
			return delta(`{"tool_calls":[{"index":0,"function":{"arguments":` + string(b) + `}}]}`)
		}
		writeSSE(w, delta(`{"role":"assistant","reasoning_content":"mail ja"}`), delta(`{"reasoning_content":"ne@example.com"}`),
			delta(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"send","arguments":""}}]}`),
			args(`{"to":"jane\u00`), args(`40exam`), args(`ple.com","n":1}`),
			`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"up-model","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`data: [DONE]`)
	})
	mask := emailPolicy("masks", safety.ActionMask)
	e := guardedEnv(t, up, &mask, nil)
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m"))
	if r.status != 200 || strings.Contains(r.body, "jane") || strings.Contains(r.body, "ple.com") ||
		!strings.Contains(r.body, `{\"to\":\"****************\",\"n\":1}`) || !strings.Contains(r.body, `"tool_calls"`) {
		t.Errorf("%d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); len(rec.Safety) != 1 || rec.Safety[0].Count != 2 {
		t.Errorf("recorded %+v", rec.Safety)
	}
}

// A thinking block's signature comes after all of its text, held text
// included, as Anthropic sends it.
func TestSafetyStreamedSignature(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w, `data: {"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":"up-model","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Ask ja"}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"ne@example.com"}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"c2ln"}}`,
			`data: {"type":"content_block_stop","index":0}`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`data: {"type":"message_stop"}`)
	})
	mask := emailPolicy("masks", safety.ActionMask)
	rt := newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0))
	rt.SafetyPolicy = &mask.ID
	e := newEnv(t, []upstream.Provider{newProvider("a", "", map[string]string{"anthropic": up.srv.URL})}, []routing.Route{rt})
	e.data.Safety = []safety.Policy{mask}
	e.apply()
	r := e.post("/v1/messages", fmt.Sprintf(messagesSSE, "m"))
	text, sig, stop := strings.Index(r.body, "****************"), strings.Index(r.body, "signature_delta"), strings.Index(r.body, "content_block_stop")
	if r.status != 200 || strings.Contains(r.body, "jane") || text < 0 || sig < text || stop < sig {
		t.Errorf("text at %d, signature at %d, stop at %d: %d %s", text, sig, stop, r.status, r.body)
	}
}

func TestSafetyWithoutAnswerCheckPassesThrough(t *testing.T) {
	up := newFake(t, chatDeltas("jane@example.com"))
	p := emailPolicy("requests", safety.ActionBlock)
	p.CheckResponse = false
	e := guardedEnv(t, up, &p, nil)
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "m")); r.status != 200 || !strings.Contains(r.body, "jane@example.com") {
		t.Errorf("%d %s", r.status, r.body)
	}
}

// A policy that cannot be applied refuses its requests.
func TestSafetyFailsClosed(t *testing.T) {
	up := newFake(t, chatDeltas("x"))
	p := emailPolicy("p", safety.ActionLog)
	e := guardedEnv(t, up, &p, nil)
	e.data.Safety = nil
	e.apply()
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 503 || up.calls.Load() != 0 {
		t.Errorf("a missing policy: %d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.ErrorKind != "content_policy_unavailable" {
		t.Errorf("recorded %+v", rec)
	}
	p.Detectors = map[string]safety.Action{"gone": safety.ActionLog}
	e.data.Safety = []safety.Policy{p}
	e.apply()
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 503 || len(e.gw.State().Problems) == 0 {
		t.Errorf("a broken policy: %d %s", r.status, r.body)
	}
}

// The policy of a route nested in the one a client names applies too.
func TestSafetyNestedRoute(t *testing.T) {
	up := newFake(t, chatDeltas("x"))
	p := emailPolicy("p", safety.ActionBlock)
	e := guardedEnv(t, up, &p, nil)
	e.data.Routes = append(e.data.Routes, newRoute("outer", routing.StrategyPriority, routing.Target{Route: "m"}))
	e.apply()
	if r := e.post("/v1/chat/completions", `{"model":"outer","messages":[{"role":"user","content":"jane@example.com"}]}`); r.status != 400 {
		t.Errorf("%d %s", r.status, r.body)
	}
}

// The other APIs that send text check the request.
func TestSafetyOtherAPIs(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"data":[],"text":"ok"}`) })
	mask, block := emailPolicy("masks", safety.ActionMask), emailPolicy("blocks", safety.ActionBlock)
	provider := newProvider("a", "", map[string]string{"openai": up.srv.URL + "/v1", "rerank": up.srv.URL + "/v1"})
	var routes []routing.Route
	for _, p := range []*safety.Policy{&mask, &block} {
		for _, kind := range []string{routing.KindEmbedding, routing.KindRerank, routing.KindSpeech, routing.KindImage, routing.KindTranscription} {
			rt := kindRoute(p.Name+"-"+kind, kind, target("a", "up", 0, 0))
			rt.SafetyPolicy = &p.ID
			routes = append(routes, rt)
		}
	}
	e := newEnv(t, []upstream.Provider{provider}, routes)
	e.data.Safety = []safety.Policy{mask, block}
	e.apply()
	e.price(map[string]*toll.Price{"up": {Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1}}})
	const who = "jane@example.com"
	for _, c := range []struct{ kind, path, body string }{
		{routing.KindEmbedding, "/v1/embeddings", `{"model":"%s","input":["` + who + `"]}`},
		{routing.KindRerank, "/v1/rerank", `{"model":"%s","query":"` + who + `","documents":["a",{"text":"` + who + `"}]}`},
		{routing.KindSpeech, "/v1/audio/speech", `{"model":"%s","voice":"alloy","input":"` + who + `"}`},
		{routing.KindImage, "/v1/images/generations", `{"model":"%s","prompt":"` + who + `"}`},
	} {
		if r := e.post(c.path, fmt.Sprintf(c.body, "masks-"+c.kind)); r.status != 200 || strings.Contains(string(up.sent()), "jane") || !strings.Contains(string(up.sent()), "****************") {
			t.Errorf("%s: %d %s, sent %s", c.path, r.status, r.body, up.sent())
		}
		calls := up.calls.Load()
		if r := e.post(c.path, fmt.Sprintf(c.body, "blocks-"+c.kind)); r.status != 400 || dig(r.json, "error", "code") != "content_blocked" || up.calls.Load() != calls {
			t.Errorf("%s: %d %s", c.path, r.status, r.body)
		}
	}
	for _, c := range []struct{ kind, path, field, file string }{
		{routing.KindImage, "/v1/images/edits", "image", "a.png"},
		{routing.KindTranscription, "/v1/audio/transcriptions", "file", "a.wav"},
	} {
		if r := e.form(c.path, map[string]string{"model": "masks-" + c.kind, "prompt": who}, c.field, c.file); r.status != 200 || strings.Contains(string(up.sent()), "jane") {
			t.Errorf("%s: %d %s", c.path, r.status, r.body)
		}
		if r := e.form(c.path, map[string]string{"model": "blocks-" + c.kind, "prompt": who}, c.field, c.file); r.status != 400 {
			t.Errorf("%s: %d %s", c.path, r.status, r.body)
		}
	}
}

func (f *fake) sent() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.body
}

type moderator struct {
	mu      sync.Mutex
	texts   []string
	flagged []string
	err     error
}

func (m *moderator) Moderate(_ context.Context, texts []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.texts = texts
	return m.flagged, m.err
}

func TestSafetyModeration(t *testing.T) {
	up := newFake(t, chatDeltas("ok"))
	p := emailPolicy("p", safety.ActionMask)
	p.CheckResponse, p.Moderation = false, safety.ActionBlock
	body := `{"model":"m","messages":[{"role":"user","content":"I am jane@example.com"}]}`
	for _, c := range []struct {
		name     string
		action   safety.Action
		mod      *moderator
		open     bool
		status   int
		kind     string
		findings int // of moderation
		found    safety.Action
	}{
		{"passes", safety.ActionBlock, &moderator{}, false, 200, "", 0, ""},
		{"blocks", safety.ActionBlock, &moderator{flagged: []string{"violence"}}, false, 400, "content_blocked", 1, safety.ActionBlock},
		{"logs", safety.ActionLog, &moderator{flagged: []string{"violence"}}, false, 200, "", 1, safety.ActionLog},
		{"fails closed", safety.ActionBlock, &moderator{err: errors.New("down")}, false, 503, "moderation_unavailable", 1, safety.ActionSkipped},
		{"fails open", safety.ActionBlock, &moderator{err: errors.New("down")}, true, 200, "", 1, safety.ActionSkipped},
		{"only logs, down", safety.ActionLog, &moderator{err: errors.New("down")}, false, 200, "", 1, safety.ActionSkipped},
		{"not configured", safety.ActionBlock, nil, false, 503, "moderation_unavailable", 1, safety.ActionSkipped},
	} {
		p.Moderation = c.action
		e := guardedEnv(t, up, &p, nil, func(o *Options) {
			if c.mod != nil {
				o.Moderator = c.mod
			}
			o.ModerationFailOpen = c.open
		})
		r := e.post("/v1/chat/completions", body)
		rec := e.rec.last(t)
		if r.status != c.status || rec.ErrorKind != c.kind || len(rec.Safety) != 1+c.findings {
			t.Errorf("%s: %d %s, recorded %+v", c.name, r.status, r.body, rec)
			continue
		}
		if c.findings > 0 && (rec.Safety[1].Rule != safety.RuleModeration || rec.Safety[1].Action != c.found) {
			t.Errorf("%s: %+v", c.name, rec.Safety)
		}
		if c.mod != nil && (len(c.mod.texts) != 1 || c.mod.texts[0] != "I am ****************") {
			t.Errorf("%s: moderated %q", c.name, c.mod.texts)
		}
	}
}

func TestSafetyWebSearchReport(t *testing.T) {
	up := newFake(t, responsesSearchUpstream)
	e := searchEnv(t, newProvider("oai", "openai", map[string]string{"responses": up.srv.URL + "/v1"}), "")
	p := safety.Policy{ID: uuid.NewV7(), Name: "p", CheckResponse: true, WordLists: []safety.WordList{{Name: "w", Action: safety.ActionMask, Words: []string{"答案"}}}}
	e.data.Safety = []safety.Policy{p}
	e.data.Routes[0].SafetyPolicy = &p.ID
	e.apply()
	searchPrice(e)
	for _, body := range []string{searchChat, searchChatSSE} {
		body = strings.Replace(body, `"force":true`, `"force":true,"raw":true`, 1)
		r := e.post("/v1/chat/completions", body)
		if r.status != 200 || strings.Contains(r.body, "答案") || !strings.Contains(r.body, "**见") || !strings.Contains(r.body, "weir_web_search") || strings.Contains(r.body, `"raw"`) {
			t.Errorf("%d %s", r.status, r.body)
		}
	}
	p.WordLists[0].Action = safety.ActionBlock
	e.data.Safety = []safety.Policy{p}
	e.apply()
	if r := e.post("/v1/chat/completions", searchChat); r.status != 400 || strings.Contains(r.body, "答案") {
		t.Errorf("%d %s", r.status, r.body)
	}
	if r := e.post("/v1/chat/completions", searchChatSSE); !strings.Contains(r.body, "content_blocked") || strings.Contains(r.body, "答案") {
		t.Errorf("%d %s", r.status, r.body)
	}
}

// form posts text fields and a small file.
func (e *env) form(path string, fields map[string]string, file, name string) response {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	f, err := mw.CreateFormFile(file, name)
	if err != nil {
		e.t.Fatal(err)
	}
	_, _ = f.Write([]byte("data"))
	_ = mw.Close()
	return e.upload(path, mw.FormDataContentType(), buf.Bytes())
}
