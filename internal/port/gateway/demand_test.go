package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/routes"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// answering answers in the dialect of the request's path.
func answering(w http.ResponseWriter, r *http.Request, body []byte) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/v1/messages"):
		anthropicUpstream(w, r, body)
	case r.URL.Path == "/v1/responses":
		writeBody(w, 200, `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"up-model","output":[{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"hi","annotations":[]}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`)
	case strings.Contains(r.URL.Path, ":generateContent"):
		geminiUpstream(w, r, body)
	default:
		openAIUpstream(w, r, body)
	}
}

// demandEnv serves route m from a provider that speaks every dialect.
func demandEnv(t *testing.T, up *fake, configure ...func(*Options)) *env {
	t.Helper()
	p := newProvider("p", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1", "responses": up.srv.URL + "/v1", "anthropic": up.srv.URL, "gemini": up.srv.URL})
	return newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("p", "up-model", 0, 0))}, configure...)
}

func withBudget(t *testing.T, tracker **budget.Tracker) func(*Options) {
	return func(o *Options) {
		var err error
		if *tracker, err = budget.New(&budget.MemoryStore{}, budget.Config{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = (*tracker).Close() })
		o.Budget = *tracker
	}
}

func (e *env) dailyBudget(limit toll.Amount) string {
	sub := spend.Subject(spend.SubjectMember, e.member.ID.String())
	e.setBudget(spend.Budget{Subject: sub, Limits: []spend.Limit{{Window: "day", Max: limit}}})
	e.apply()
	return sub
}

const (
	chatPath   = "/v1/chat/completions"
	respPath   = "/v1/responses"
	msgPath    = "/v1/messages"
	geminiPath = "/v1beta/models/m:generateContent"
)

// with is a minimal request for a path with more members.
func with(path, members string) string {
	base := map[string]string{
		chatPath: `"model":"m","messages":[{"role":"user","content":"hi"}]`, respPath: `"model":"m","input":"hi"`,
		msgPath: `"model":"m","max_tokens":10,"messages":[{"role":"user","content":"hi"}]`, geminiPath: `"contents":[{"role":"user","parts":[{"text":"hi"}]}]`,
	}[path]
	if strings.Contains(members, `"input":`) {
		base = `"model":"m"`
	}
	if members != "" {
		base += "," + members
	}
	return "{" + base + "}"
}

// What costs more than tokens, or has another model answer, is refused with a
// reason before any upstream sees it.
func TestUnpricedFeaturesAreRefused(t *testing.T) {
	up := newFake(t, answering)
	e := demandEnv(t, up)
	for _, tc := range []struct{ path, members, names string }{
		{respPath, `"tools":[{"type":"image_generation"}]`, "image_generation"},
		{respPath, `"tools":[{"type":"code_interpreter","container":{"type":"auto"}}]`, "code_interpreter"},
		{respPath, `"tools":[{"type":"file_search","vector_store_ids":["v"]}]`, "file_search"},
		{respPath, `"tools":[{"type":"shell","environment":{"type":"container_auto"}}]`, "shell"},
		{respPath, `"tools":[{"type":"namespace","name":"n","tools":[{"type":"image_generation"}]}]`, "image_generation"},
		{respPath, `"input":[{"type":"additional_tools","role":"developer","tools":[{"type":"image_generation"}]}]`, "image_generation"},
		{respPath, `"tools":[{"\u0074ype":"image\u005fgeneration"}]`, "image_generation"},
		{respPath, `"input":[{"type":"mcp_list_tools","server_label":"s","tools":[{"name":"f"}]},{"type":"tool_search_output","tools":[{"type":"code_interpreter"}]}]`, "code_interpreter"},
		{respPath, `"background":true`, "background"},
		{chatPath, `"deferred":true`, "deferred"},
		{chatPath, `"Deferred":true`, "Deferred"},
		{chatPath, `"tools":[{"type":"code_interpreter"}]`, "code_interpreter"},
		{chatPath, `"models":["other"]`, "other"},
		{chatPath, `"route":"fallback"`, "route"},
		{chatPath, `"plugins":[{"id":"web"}]`, "plugins"},
		{chatPath, `"provider":{"sort":"price"}`, "provider"},
		{chatPath, `"fallbacks":[{"model":"other"}]`, "other"},
		{chatPath, `"Service_Tier":"priority"`, "Service_Tier"},
		{chatPath, `"service_tier":"priority"`, "priority"},
		{msgPath, `"tools":[{"type":"advisor_20260301","name":"advisor","model":"other"}]`, "other"},
		{msgPath, `"tools":[{"type":"code_execution_20250825","name":"code_execution"}]`, "code_execution"},
		{msgPath, `"speed":"fast"`, "fast"},
		{msgPath, `"inference_geo":"us"`, "inference_geo"},
		{geminiPath, `"tools":[{"googleMaps":{}}]`, "googleMaps"},
		{geminiPath, `"tools":{"file_search":{}}`, "file_search"},
		{geminiPath, `"serviceTier":"priority"`, "priority"},
	} {
		if tc.names == "other" {
			e.setModels("m")
		} else {
			e.setModels()
		}
		r := e.post(tc.path, with(tc.path, tc.members))
		msg, _ := dig(r.json, "error", "message").(string)
		if r.status != 400 || !strings.Contains(msg, tc.names) {
			t.Errorf("%s %s: %d %s", tc.path, tc.members, r.status, r.body)
			continue
		}
		if rec := e.rec.last(t); rec.ErrorKind != unpricedFeature || rec.Cost != 0 {
			t.Errorf("%s: record %q %v", tc.members, rec.ErrorKind, rec.Cost)
		}
	}
	if n := up.calls.Load(); n != 0 {
		t.Errorf("%d requests went upstream", n)
	}
}

// setModels limits the member's key to models.
func (e *env) setModels(models ...string) {
	k := e.keyRec
	k.Allowed = models
	e.setKey(k)
}

// Tools that a client runs, or that cost their tokens only, pass as they came.
func TestOrdinaryRequestsPass(t *testing.T) {
	up := newFake(t, answering)
	e := demandEnv(t, up)
	for _, tc := range []struct{ path, members string }{
		{chatPath, ``},
		{chatPath, `"n":1,"service_tier":"auto","tools":[{"type":"function","function":{"name":"image_generation"}},{"type":"custom","custom":{"name":"c"}}]`},
		{chatPath, `"service_tier":"flex","models":null,"plugins":[],"background":false`},
		{respPath, `"background":false,"tools":[{"type":"function","name":"f"},{"type":"custom","name":"apply"},{"type":"local_shell"},{"type":"shell","environment":{"type":"local"}},{"type":"mcp","server_label":"s","server_url":"https://example.com"},{"type":"namespace","name":"n","tools":[{"type":"function","name":"g"}]}]`},
		{respPath, `"input":[{"role":"user","content":"hi"}]`},
		// An earlier answer's list of an MCP server's tools, which have no type.
		{respPath, `"tools":[{"type":"mcp","server_label":"s","server_url":"https://example.com"}],"input":[{"role":"user","content":"hi"},{"type":"mcp_list_tools","id":"mcpl_1","server_label":"s","tools":[{"name":"roll","description":"d","input_schema":{"type":"object"},"annotations":null}]},{"role":"user","content":"again"}]`},
		{chatPath, `"deferred":false`},
		{msgPath, `"service_tier":"auto","speed":"standard","tools":[{"name":"f","input_schema":{"type":"object"}},{"type":"bash_20250124","name":"bash"},{"type":"text_editor_20250728","name":"e"},{"type":"memory_20250818","name":"memory"},{"type":"web_fetch_20250910","name":"web_fetch"}]`},
		{geminiPath, `"tools":[{"functionDeclarations":[{"name":"f"}]},{"codeExecution":{}},{"url_context":{}},{"mcpServers":[{"name":"s","streamableHttpTransport":{"url":"https://example.com"}}]}]`},
	} {
		n := up.calls.Load()
		r := e.post(tc.path, with(tc.path, tc.members))
		if r.status != 200 || up.calls.Load() != n+1 {
			t.Errorf("%s %s: %d %s", tc.path, tc.members, r.status, r.body)
			continue
		}
		if rec := e.rec.last(t); rec.Cost != 105_000 || rec.Unpriced {
			t.Errorf("%s: cost %v unpriced %v", tc.members, rec.Cost, rec.Unpriced)
		}
	}
}

// The check is of the request as it is sent: what a rewrite rule sets is the
// admin's choice, and what one takes away is not asked for.
func TestRewriteRulesDecideFeatures(t *testing.T) {
	up := newFake(t, answering)
	e := demandEnv(t, up)
	rule := func(r rewrite.Rule) {
		e.data.Routes[0].Rewrite = []rewrite.Rule{r}
		e.apply()
	}
	provider := jsontext.Value(`{"order":["a"]}`)
	rule(rewrite.Rule{Set: map[string]jsontext.Value{"provider": provider}})
	for _, members := range []string{``, `"provider":{"order":["b"]}`} {
		if r := e.post(chatPath, with(chatPath, members)); r.status != 200 {
			t.Errorf("set by a rule: %d %s", r.status, r.body)
		}
		if _, body := up.request(); jsonText(body["provider"]) != string(provider) {
			t.Errorf("sent %s", jsonText(body))
		}
	}
	// A default gives way to the client's own, which is still the client's.
	rule(rewrite.Rule{Default: map[string]jsontext.Value{"provider": provider}})
	if r := e.post(chatPath, with(chatPath, ``)); r.status != 200 {
		t.Errorf("default of a rule: %d %s", r.status, r.body)
	}
	if r := e.post(chatPath, with(chatPath, `"provider":{"order":["b"]}`)); r.status != 400 {
		t.Errorf("client's own beside a default: %d", r.status)
	}
	rule(rewrite.Rule{Remove: []string{"service_tier"}})
	if r := e.post(chatPath, with(chatPath, `"service_tier":"priority"`)); r.status != 200 {
		t.Errorf("removed by a rule: %d %s", r.status, r.body)
	}
}

// gateway.hosted_tools lets hosted tools through unpriced, though not where
// the cost has to be known, nor with a model the key may not use.
func TestHostedToolsSetting(t *testing.T) {
	up := newFake(t, answering)
	var tracker *budget.Tracker
	e := demandEnv(t, up, withBudget(t, &tracker), func(o *Options) { o.HostedTools = []string{"code_interpreter", "advisor"} })
	code := with(respPath, `"tools":[{"type":"code_interpreter"}]`)
	if r := e.post(respPath, code); r.status != 200 {
		t.Errorf("allowed: %d %s", r.status, r.body)
	}
	if r := e.post(respPath, with(respPath, `"tools":[{"type":"image_generation"}]`)); r.status != 400 {
		t.Errorf("another: %d", r.status)
	}
	advisor := with(msgPath, `"tools":[{"type":"advisor_20260301","name":"advisor","model":"other"}]`)
	if r := e.post(msgPath, advisor); r.status != 200 {
		t.Errorf("advisor: %d %s", r.status, r.body)
	}
	e.setModels("m")
	if r := e.post(msgPath, advisor); r.status != 400 || !strings.Contains(r.body, "other") {
		t.Errorf("advisor of a model the key may not use: %d %s", r.status, r.body)
	}
	e.setModels("m", "other")
	if r := e.post(msgPath, advisor); r.status != 200 {
		t.Errorf("advisor of a model the key may use: %d %s", r.status, r.body)
	}
	e.dailyBudget(100 * toll.Dollar)
	if r := e.post(respPath, code); r.status != 400 {
		t.Errorf("under a budget: %d %s", r.status, r.body)
	}
}

// The hold covers every answer asked for, and all a model can write when the
// request sets no limit.
func TestReservationCoversTheRequest(t *testing.T) {
	up := newFake(t, nil)
	var tracker *budget.Tracker
	e := demandEnv(t, up, withBudget(t, &tracker), func(o *Options) { o.DefaultMaxTokens = 1000 })
	sub := e.dailyBudget(100 * toll.Dollar)
	var held toll.Amount
	up.handle = func(w http.ResponseWriter, r *http.Request, body []byte) {
		s, _ := tracker.Spent(r.Context(), sub, budget.Day)
		held = s.Reserved
		answering(w, r, body)
	}
	hold := func(path, members string) toll.Amount {
		t.Helper()
		held = 0
		if r := e.post(path, with(path, members)); r.status != 200 {
			t.Fatalf("%s %s: %d %s", path, members, r.status, r.body)
		}
		return held
	}
	const out = 15_000 // of an output token
	for _, tc := range []struct {
		path, members string
		output        toll.Amount
	}{
		{chatPath, `"max_tokens":100`, 100},
		{chatPath, `"max_tokens":100,"max_completion_tokens":400`, 400},
		{chatPath, `"max_tokens":100,"n":8`, 800},
		{chatPath, `"max_tokens":"100","n":"8"`, 800},
		{chatPath, ``, 1000},
		{chatPath, `"n":3`, 3000},
		{geminiPath, `"generationConfig":{"candidateCount":4,"maxOutputTokens":100}`, 400},
		{geminiPath, `"generation_config":{"candidate_count":4,"max_output_tokens":100}`, 400},
	} {
		// The input is estimated from the body, and small.
		if got := hold(tc.path, tc.members); got < tc.output*out || got > tc.output*out+300_000 {
			t.Errorf("%s holds %v, want %v and the input", tc.members, got, tc.output*out)
		}
	}
	// A rule's limit counts, not the client's.
	e.data.Routes[0].Rewrite = []rewrite.Rule{{Set: map[string]jsontext.Value{"max_tokens": jsontext.Value(`5000`)}}}
	e.apply()
	if got := hold(chatPath, `"max_tokens":10`); got < 5000*out {
		t.Errorf("a raised limit holds %v", got)
	}
}

// A service tier or speed costs what the price lists for it, as the provider
// says it served the request.
func TestServiceTierIsPriced(t *testing.T) {
	served := ""
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if strings.HasPrefix(r.URL.Path, "/v1/messages") {
			writeBody(w, 200, `{"id":"msg_1","type":"message","role":"assistant","model":"up-model","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5`+served+`}}`)
			return
		}
		writeBody(w, 200, `{"id":"c","object":"chat.completion","created":1,"model":"up-model"`+served+`,"choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	})
	e := demandEnv(t, up)
	double := toll.ServiceTier{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 6 * toll.DollarPerMillion, toll.OutputTokens: 30 * toll.DollarPerMillion}}
	e.prices.SetModels([]routing.Model{{Name: "up-model", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
		toll.InputTokens: 3 * toll.DollarPerMillion, toll.OutputTokens: 15 * toll.DollarPerMillion,
	}, ServiceTiers: map[string]toll.ServiceTier{"priority": double, "fast": double}}}})
	for _, tc := range []struct {
		path, members, served string
		cost                  toll.Amount
		unpriced              bool
	}{
		{chatPath, `"service_tier":"priority"`, ``, 210_000, false},
		{chatPath, `"service_tier":"priority"`, `,"service_tier":"priority"`, 210_000, false},
		{chatPath, `"service_tier":"priority"`, `,"service_tier":"default"`, 105_000, false},
		{chatPath, ``, `,"service_tier":"priority"`, 210_000, false}, // the project's default
		{chatPath, ``, `,"service_tier":"ultrafast"`, 105_000, true},
		{msgPath, `"speed":"fast"`, `,"speed":"fast"`, 210_000, false},
		{msgPath, `"speed":"fast"`, `,"speed":"standard"`, 105_000, false},
	} {
		served = tc.served
		if r := e.post(tc.path, with(tc.path, tc.members)); r.status != 200 {
			t.Errorf("%s: %d %s", tc.members, r.status, r.body)
			continue
		}
		if rec := e.rec.last(t); rec.Cost != tc.cost || rec.Unpriced != tc.unpriced {
			t.Errorf("%s served %s: cost %v unpriced %v", tc.members, tc.served, rec.Cost, rec.Unpriced)
		}
	}
}

// An answer that the provider still writes leaves its cost unknown and the
// hold on the budgets.
func TestBackgroundAnswerKeepsTheHold(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"id":"resp_1","object":"response","created_at":1,"status":"queued","background":true,"model":"up-model","output":[],"usage":null}`)
	})
	var tracker *budget.Tracker
	e := demandEnv(t, up, withBudget(t, &tracker))
	e.data.Routes[0].Rewrite = []rewrite.Rule{{Set: map[string]jsontext.Value{"background": jsontext.Value(`true`)}}}
	sub := e.dailyBudget(100 * toll.Dollar)
	if r := e.post(respPath, with(respPath, `"max_output_tokens":100`)); r.status != 200 || dig(r.json, "status") != "queued" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.CostStatus != usage.CostUnknown || rec.Cost != 0 {
		t.Errorf("record %+v", rec)
	}
	if s, err := tracker.Spent(t.Context(), sub, budget.Day); err != nil || s.Reserved < 1_500_000 && s.Spent < 1_500_000 {
		t.Errorf("spent %+v %v", s, err)
	}
}

// xAI answers a deferred request with an ID alone, also in Chat Completions.
func TestDeferredAnswerKeepsTheHold(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"request_id":"abc"}`) })
	var tracker *budget.Tracker
	e := demandEnv(t, up, withBudget(t, &tracker))
	e.data.Routes[0].Rewrite = []rewrite.Rule{{Set: map[string]jsontext.Value{"deferred": jsontext.Value(`true`)}}}
	sub := e.dailyBudget(100 * toll.Dollar)
	if r := e.post(chatPath, with(chatPath, `"max_tokens":100`)); r.status != 200 || dig(r.json, "request_id") != "abc" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.CostStatus != usage.CostUnknown || rec.Cost != 0 {
		t.Errorf("record %+v", rec)
	}
	if s, err := tracker.Spent(t.Context(), sub, budget.Day); err != nil || s.Reserved < 1_500_000 && s.Spent < 1_500_000 {
		t.Errorf("spent %+v %v", s, err)
	}
}

// A request that sets no output limit gets one under a budget when the model
// can write more than weir asks for, and the hold is of that one.
func TestBudgetsLimitTheOutput(t *testing.T) {
	up := newFake(t, nil)
	var tracker *budget.Tracker
	e := demandEnv(t, up, withBudget(t, &tracker), func(o *Options) { o.MaxOutputTokens = 30_000 })
	e.data.Models = []routing.Model{{Name: "up-model", ContextWindow: 1 << 20, MaxOutputTokens: 1 << 20}}
	e.apply()
	var sub string
	var held toll.Amount
	up.handle = func(w http.ResponseWriter, r *http.Request, body []byte) {
		s, _ := tracker.Spent(r.Context(), sub, budget.Day)
		held = s.Reserved
		answering(w, r, body)
	}
	send := func(path, members string, status int) map[string]any {
		t.Helper()
		held = 0
		if r := e.post(path, with(path, members)); r.status != status {
			t.Fatalf("%s %s: %d %s", path, members, r.status, r.body)
		}
		_, body := up.request()
		return body
	}
	if body := send(chatPath, ``, 200); body["max_tokens"] != nil {
		t.Errorf("without a budget: sent %s", jsonText(body))
	}
	const out = 15_000 // of an output token; the model could write for 15.7 dollars
	sub = e.dailyBudget(10 * toll.Dollar)
	for _, tc := range []struct {
		path, members string
		at            []any
		answers       toll.Amount
	}{
		{chatPath, ``, []any{"max_tokens"}, 1},
		{chatPath, `"max_tokens":null,"n":2`, []any{"max_tokens"}, 2},
		{respPath, ``, []any{"max_output_tokens"}, 1},
		{geminiPath, ``, []any{"generationConfig", "maxOutputTokens"}, 1},
		{geminiPath, `"generation_config":{"candidate_count":2}`, []any{"generation_config", "maxOutputTokens"}, 2},
	} {
		body := send(tc.path, tc.members, 200)
		want := tc.answers * 30_000 * out
		if got := dig(body, tc.at...); got != 30_000.0 || held < want || held > want+300_000 {
			t.Errorf("%s %s: sent %s, held %v, want %v", tc.path, tc.members, jsonText(body), held, want)
		}
	}
	// The client's own stands, and what weir cannot read as a limit is not
	// taken for one: the hold is of all that the model can write.
	if body := send(chatPath, `"max_tokens":50000`, 200); body["max_tokens"] != 50_000.0 || held < 50_000*out {
		t.Errorf("the client's: sent %s, held %v", jsonText(body), held)
	}
	send(chatPath, `"max_completion_tokens":-1`, 429)
	// So does what a rewrite rule says of the member.
	e.data.Routes[0].Rewrite = []rewrite.Rule{{Remove: []string{"max_tokens"}}}
	e.apply()
	send(chatPath, ``, 429)
	e.data.Routes[0].Rewrite = []rewrite.Rule{{Default: map[string]jsontext.Value{"max_tokens": jsontext.Value(`40000`)}}}
	e.apply()
	if body := send(chatPath, ``, 200); body["max_tokens"] != 40_000.0 || held < 40_000*out {
		t.Errorf("a rule's default: sent %s, held %v", jsonText(body), held)
	}
}

// plainModels is a catalog whose models do not reason.
type plainModels struct{}

func (plainModels) Lookup(string) (routes.ModelInfo, bool) { return routes.ModelInfo{}, true }

// Some vendors' max_tokens leaves out the reasoning. Under a budget weir limits
// the whole output with max_completion_tokens where the model takes that, and
// otherwise holds all that it can write, also for a client's max_tokens.
func TestBudgetsHoldTheReasoning(t *testing.T) {
	const most, out = 262_144, 15_000 // the model's output limit, and the price of a token
	unknown := func(*inference.RouterOptions) {}
	plain := func(o *inference.RouterOptions) { o.Catalog = plainModels{} }
	const ark, qwen, old, sf = "doubao-seed-2-1-pro-260915", "qwen3.7-plus", "qwen-plus", "deepseek-ai/DeepSeek-V4"
	for _, tc := range []struct {
		preset, model string
		catalog       func(*inference.RouterOptions)
		path, members string
		sent          string // the limits that go upstream
		held          int
	}{
		{"volcengine", ark, unknown, chatPath, ``, `{"max_completion_tokens":32768}`, 32_768},
		{"volcengine", ark, plain, chatPath, `"n":2`, `{"max_completion_tokens":32768}`, 2 * 32_768},
		{"volcengine", ark, plain, chatPath, `"max_tokens":1000`, `{"max_tokens":1000}`, most},
		{"volcengine", ark, unknown, chatPath, `"max_completion_tokens":1000`, `{"max_completion_tokens":1000}`, 1000},
		{"volcengine", ark, unknown, chatPath, `"max_tokens":300000`, `{"max_tokens":300000}`, 300_000},
		{"volcengine", "doubao-seed-2-2-turbo-261215", unknown, chatPath, `"max_tokens":1000`, `{"max_tokens":1000}`, 1000},
		{"volcengine", "ep-20260101-abcde", unknown, chatPath, ``, `{}`, most},
		{"bailian", qwen, unknown, chatPath, ``, `{"max_completion_tokens":32768}`, 32_768},
		{"bailian", qwen, unknown, chatPath, `"max_tokens":1000,"max_completion_tokens":500`, `{"max_completion_tokens":500,"max_tokens":1000}`, 500},
		{"bailian", qwen, unknown, msgPath, ``, `{"max_tokens":10}`, most},
		{"bailian", old, unknown, chatPath, ``, `{}`, most},
		{"bailian", old, plain, chatPath, ``, `{"max_tokens":32768}`, 32_768},
		{"siliconflow", sf, unknown, chatPath, ``, `{}`, most},
		{"siliconflow", sf, unknown, chatPath, `"max_completion_tokens":1000`, `{"max_completion_tokens":1000}`, most},
		{"siliconflow", sf, plain, chatPath, `"max_tokens":1000`, `{"max_tokens":1000}`, 1000},
		{"siliconflow", sf, plain, chatPath, `"max_tokens":1000,"enable_thinking":true`, `{"max_tokens":1000}`, most},
		{"deepseek", "deepseek-v4-pro", unknown, chatPath, ``, `{"max_tokens":32768}`, 32_768},
	} {
		up := newFake(t, nil)
		var tracker *budget.Tracker
		p := newProvider("p", tc.preset, map[string]string{"openai": up.srv.URL + "/v1"})
		if tc.path == msgPath {
			p.Endpoints["anthropic"] = up.srv.URL
		}
		e := newRoutedEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("p", tc.model, 0, 0))}, tc.catalog, withBudget(t, &tracker))
		model := routing.Model{Name: tc.model, ContextWindow: 1 << 20, MaxOutputTokens: most, Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
			toll.InputTokens: 3 * toll.DollarPerMillion, toll.OutputTokens: 15 * toll.DollarPerMillion}}}
		e.prices.SetModels([]routing.Model{model})
		e.data.Models = []routing.Model{model}
		e.apply()
		sub := e.dailyBudget(10 * toll.Dollar)
		var held toll.Amount
		up.handle = func(w http.ResponseWriter, r *http.Request, body []byte) {
			s, _ := tracker.Spent(r.Context(), sub, budget.Day)
			held = s.Reserved
			answering(w, r, body)
		}
		name := tc.preset + " " + tc.model + " " + tc.members
		if r := e.post(tc.path, with(tc.path, tc.members)); r.status != 200 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
			continue
		}
		_, body := up.request()
		limits := map[string]any{}
		for _, m := range []string{"max_tokens", "max_completion_tokens"} {
			if v, ok := body[m]; ok {
				limits[m] = v
			}
		}
		if want := toll.Amount(tc.held) * out; jsonText(limits) != tc.sent || held < want || held > want+300_000 {
			t.Errorf("%s: sent %s, held %v, want %s, %v", name, jsonText(limits), held, tc.sent, want)
		}
	}
}

// The search API of DashScope takes the limit among its parameters.
func TestLimitsOfASearch(t *testing.T) {
	c := inference.Candidate{Up: &inference.Upstream{}, Target: routing.Target{Model: "qwen3.7-plus"}, Endpoint: upstream.Endpoint{Dialect: upstream.DialectOpenAI, Compat: true}}
	for _, tc := range []struct {
		adapter, model string
		want           outputLimits
	}{
		{upstream.SearchDashScope, "qwen3.7-plus", outputLimits{at: "parameters.max_tokens", apart: true, whole: "parameters.max_completion_tokens"}},
		{upstream.SearchDashScope, "qwen-plus", outputLimits{at: "parameters.max_tokens", apart: true}},
		{upstream.SearchArk, "doubao-seed-2-1-pro-260915", outputLimits{at: "max_output_tokens"}},
	} {
		ad, _ := websearch.Lookup(tc.adapter)
		c.Target.Model = tc.model
		if got := limitsOf(c, ad); got != tc.want {
			t.Errorf("%s %s: %+v", tc.adapter, tc.model, got)
		}
	}
}

// A rule that caps the output limit caps the one weir asks for as well, by
// either name of the member, and the hold is of that one.
func TestCapsApplyToTheLimitOfABudget(t *testing.T) {
	up := newFake(t, nil)
	var tracker *budget.Tracker
	e := demandEnv(t, up, withBudget(t, &tracker))
	e.data.Models = []routing.Model{{Name: "up-model", ContextWindow: 1 << 20, MaxOutputTokens: 1 << 20}}
	sub := e.dailyBudget(20 * toll.Dollar)
	var held toll.Amount
	up.handle = func(w http.ResponseWriter, r *http.Request, body []byte) {
		s, _ := tracker.Spent(r.Context(), sub, budget.Day)
		held = s.Reserved
		answering(w, r, body)
	}
	for _, tc := range []struct {
		path, members, member string
		most                  float64
		at                    []any
		want                  any
		held                  toll.Amount
	}{
		{chatPath, ``, "max_tokens", 8192, []any{"max_tokens"}, 8192.0, 8192},
		{chatPath, ``, "max_completion_tokens", 8192, []any{"max_tokens"}, 8192.0, 8192},
		{chatPath, ``, "max_tokens", 50_000, []any{"max_tokens"}, 32_768.0, 32_768},
		{chatPath, `"max_tokens":50000`, "max_tokens", 8192, []any{"max_tokens"}, 8192.0, 8192},
		{chatPath, ``, "max_tokens", 0, []any{"max_tokens"}, nil, 996_000},
		{respPath, ``, "max_output_tokens", 8192, []any{"max_output_tokens"}, 8192.0, 8192},
		{geminiPath, ``, "generationConfig.maxOutputTokens", 8192, []any{"generationConfig", "maxOutputTokens"}, 8192.0, 8192},
		{geminiPath, `"generation_config":{}`, "generationConfig.maxOutputTokens", 8192, []any{"generation_config", "maxOutputTokens"}, 8192.0, 8192},
	} {
		e.data.Routes[0].Rewrite = []rewrite.Rule{{Cap: map[string]float64{tc.member: tc.most}}}
		e.apply()
		if r := e.post(tc.path, with(tc.path, tc.members)); r.status != 200 {
			t.Errorf("%s %s: %d %s", tc.path, tc.member, r.status, r.body)
			continue
		}
		_, body := up.request()
		if got, want := dig(body, tc.at...), tc.held*15_000; got != tc.want || held < want || held > want+5_000_000 {
			t.Errorf("%s %s %v: sent %s, held %v, want %v", tc.path, tc.member, tc.most, jsonText(body), held, want)
		}
	}
}

func TestLimitMember(t *testing.T) {
	for _, tc := range []struct {
		dialect string
		compat  bool
		want    string
	}{
		{upstream.DialectOpenAI, false, "max_completion_tokens"}, {upstream.DialectOpenAI, true, "max_tokens"},
		{upstream.DialectAnthropic, false, "max_tokens"}, {upstream.DialectResponses, true, "max_output_tokens"},
	} {
		if got := limitMember(tc.dialect, tc.compat); got != tc.want {
			t.Errorf("%s %t: %s", tc.dialect, tc.compat, got)
		}
	}
}

// What nests is read once, however deep: a level more costs no copy of what is
// below it.
func TestNestedValuesAreNotCopied(t *testing.T) {
	const levels = 190
	blob := strings.Repeat("Aa0b", 1<<20/4)
	for name, body := range map[string]string{
		"models":     `{"models":` + strings.Repeat("[", levels) + `"` + blob + `"` + strings.Repeat("]", levels) + `}`,
		"model":      `{"models":` + strings.Repeat(`{"model":`, levels) + `"` + blob + `"` + strings.Repeat("}", levels) + `}`,
		"namespaces": `{"tools":[` + strings.Repeat(`{"type":"namespace","tools":[`, levels/2) + `{"type":"function","name":"` + blob + `"}` + strings.Repeat("]}", levels/2) + `]}`,
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte(body)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if _, err := readDemand(upstream.DialectResponses, data); err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&after)
			// A name is copied once.
			if got := after.TotalAlloc - before.TotalAlloc; got > uint64(4*len(data)) {
				t.Errorf("%d bytes for a body of %d", got, len(data))
			}
		})
	}
}

// Usage that no price covers marks the request unpriced.
func TestOtherCallsAreUnpriced(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"up-model","output":[{"type":"image_generation_call","id":"i","status":"completed","result":"aGk="}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`)
	})
	e := demandEnv(t, up, func(o *Options) { o.HostedTools = []string{"image_generation"} })
	if r := e.post(respPath, with(respPath, `"tools":[{"type":"image_generation"}]`)); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); !rec.Unpriced || rec.Cost != 105_000 {
		t.Errorf("cost %v unpriced %v", rec.Cost, rec.Unpriced)
	}
}

// Requests nested deeper than any client's are refused as they come.
func TestDeepRequestsAreRefused(t *testing.T) {
	up := newFake(t, answering)
	e := demandEnv(t, up)
	deep := strings.Repeat(`{"properties":{"a":`, 1000) + `{}` + strings.Repeat(`}}`, 1000)
	for _, tc := range []struct{ path, members string }{
		{geminiPath, `"tools":[{"functionDeclarations":[{"name":"f","parameters":` + deep + `}]}]`},
		{chatPath, `"tools":[{"type":"function","function":{"name":"f","parameters":` + deep + `}}]`},
	} {
		if r := e.post(tc.path, with(tc.path, tc.members)); r.status != 400 {
			t.Errorf("%s: %d", tc.path, r.status)
		}
	}
	if up.calls.Load() != 0 {
		t.Error("a deep request went upstream")
	}
}

// Requests that the caller's own subscription pays for keep their hosted
// tools, tiers and speeds.
func TestOwnAccountsKeepTheirFeatures(t *testing.T) {
	e, sent := subscriptionEnv(t)
	headers := map[string]string{"Authorization": "Bearer caller-token", "ChatGPT-Account-ID": "ws", "X-Weir-Key": e.key}
	body := `{"model":"gpt-x","stream":true,"store":false,"service_tier":"priority","tools":[{"type":"image_generation"},{"type":"web_search"},{"type":"custom","name":"apply_patch"}],"input":[{"role":"user","content":"hi"}]}`
	r := e.do(http.MethodPost, codexResponsesPath, body, headers)
	if r.status != 200 || !strings.Contains(*sent, "image_generation") || !strings.Contains(*sent, `"priority"`) {
		t.Errorf("codex: %d %s, sent %s", r.status, r.body, *sent)
	}
	r = e.post(claudeMessagesPath, `{"model":"claude-x","max_tokens":32,"speed":"fast","tools":[{"type":"advisor_20260301","name":"advisor","model":"claude-x"}],"messages":[{"role":"user","content":"hi"}]}`)
	if r.status != 200 || !strings.Contains(*sent, "advisor") || !strings.Contains(*sent, `"fast"`) {
		t.Errorf("claude: %d %s, sent %s", r.status, r.body, *sent)
	}
	if r = e.post(claudeMessagesPath, `{"model":"claude-x","max_tokens":32,"tools":[{"type":"advisor_20260301","name":"advisor","model":"claude-y"}],"messages":[{"role":"user","content":"hi"}]}`); r.status != 200 {
		t.Errorf("claude with another model: %d %s", r.status, r.body)
	}
	e.setModels("claude-x")
	if r = e.post(claudeMessagesPath, `{"model":"claude-x","max_tokens":32,"tools":[{"type":"advisor_20260301","name":"advisor","model":"claude-y"}],"messages":[{"role":"user","content":"hi"}]}`); r.status != 400 {
		t.Errorf("claude with a model the key may not use: %d %s", r.status, r.body)
	}
}

// subscriptionEnv serves the caller's Codex login and linked Claude account,
// and tells the last body sent.
func subscriptionEnv(t *testing.T) (*env, *string) {
	t.Helper()
	providers := []upstream.Provider{{Name: "codex", Preset: upstream.PresetCodex}, {Name: "linked", Preset: upstream.PresetClaude}}
	e := newEnv(t, providers, []routing.Route{
		newRoute("gpt-x", routing.StrategyPriority, routing.Target{Provider: "codex", Model: "gpt-x"}),
		newRoute("claude-x", routing.StrategyPriority, routing.Target{Provider: "linked", Model: "claude-x"}),
	}, func(o *Options) {
		o.ClaudeToken = func(context.Context, uuid.UUID, uuid.UUID) (string, error) { return "current", nil }
	})
	secret, _ := json.Marshal(upstream.OAuthGrant{Preset: upstream.PresetClaude, Owner: e.member.ID, Subject: "s", ClientID: "c", Access: "a", Refresh: "r"})
	e.data.Providers[1].Credentials = []upstream.Credential{{ID: uuid.NewV4(), Label: "one", Secret: string(secret)}}
	sent := new(string)
	client := &http.Client{Transport: codexTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		*sent = string(b)
		typ, body := "application/json", `{"type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":3,"output_tokens":1},"stop_reason":"end_turn"}`
		if strings.HasSuffix(r.URL.Path, "/responses") {
			typ, body = "text/event-stream", "event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"resp_1","model":"gpt-x","status":"completed","output":[],"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`+"\n\n"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {typ}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	e.gw.Apply(inference.Build(e.data, testWire, func(string) (*http.Client, error) { return client, nil }))
	return e, sent
}

// A vendor's own way to turn on its web search follows the route's web search
// mode, as the standard one does, and its searches are counted.
func TestVendorSearchFollowsTheMode(t *testing.T) {
	asks := []struct{ path, members, sent string }{
		{chatPath, `"enable_search":true`, "enable_search"},
		{chatPath, `"enable\u005fsearch":true`, "enable_search"},
		{chatPath, `"search_parameters":{"mode":"on"}`, "search_parameters"},
		{chatPath, `"web_search_options":{}`, "web_search_options"},
		{chatPath, `"tools":[{"type":"web_search","web_search":{"enable":true}}]`, "tools"},
		{chatPath, `"tools":[{"type":"builtin_function","function":{"name":"$web_search"}}]`, "tools"},
		{respPath, `"tools":[{"type":"web\u005fsearch"}]`, "tools"},
		{geminiPath, `"tools":[{"google\u0053earch":{}}]`, "tools"},
		{geminiPath, `"tools":[{"enterpriseWebSearch":{}}]`, "tools"},
		{geminiPath, `"tools":{"googleSearch":{}}`, "tools"},
		{respPath, `"tools":[{"type":"namespace","name":"n","tools":[{"type":"web_search"}]}]`, "tools"},
	}
	for _, mode := range []string{upstream.WebSearchReject, upstream.WebSearchOff} {
		up := newFake(t, answering)
		e := demandEnv(t, up)
		e.data.Routes[0].WebSearch = mode
		e.apply()
		for _, a := range asks {
			n := up.calls.Load()
			r := e.post(a.path, with(a.path, a.members))
			if mode == upstream.WebSearchReject {
				if r.status != 400 || up.calls.Load() != n {
					t.Errorf("reject %s: %d %s", a.members, r.status, r.body)
				}
				continue
			}
			if _, body := up.request(); r.status != 200 || body[a.sent] != nil {
				t.Errorf("off %s: %d, sent %s", a.members, r.status, jsonText(body))
			}
		}
		// So do the items of input that load tools.
		n := up.calls.Load()
		r := e.post(respPath, with(respPath, `"input":[{"type":"additional_tools","role":"developer","tools":[{"type":"web_search"}]},{"role":"user","content":"hi"}]`))
		if mode == upstream.WebSearchReject {
			if r.status != 400 || up.calls.Load() != n {
				t.Errorf("reject an item: %d %s", r.status, r.body)
			}
		} else if _, body := up.request(); r.status != 200 || strings.Contains(jsonText(body), "web_search") {
			t.Errorf("off, an item: %d, sent %s", r.status, jsonText(body))
		}
		// Neither a mention nor a switch that is off asks to search.
		for _, members := range []string{`"enable_search":false`, `"user":"web_search google_search"`, `"search_parameters":{"mode":"off"}`} {
			if r := e.post(chatPath, with(chatPath, members)); r.status != 200 {
				t.Errorf("%s %s: %d %s", mode, members, r.status, r.body)
			}
		}
	}

	// Without a mode the vendor's member passes, and the search is priced.
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"plugins":{"search":{"count":2}}}}`)
	})
	e := demandEnv(t, up)
	searchPrice(e)
	if r := e.post(chatPath, with(chatPath, `"enable_search":true`)); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if _, body := up.request(); body["enable_search"] != true {
		t.Errorf("sent %s", jsonText(body))
	}
	if rec := e.rec.last(t); rec.WebSearchCalls != 2 || rec.Cost != 20_105_000 {
		t.Errorf("searches %d cost %v", rec.WebSearchCalls, rec.Cost)
	}
}

// OpenAI's search models search for every request, and answer without saying
// so.
func TestSearchModelsCountTheirSearch(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := newProvider("oai", "openai", map[string]string{"openai": up.srv.URL + "/v1"})
	p.WebSearch = &upstream.WebSearch{Mode: upstream.WebSearchNative, Adapter: upstream.SearchOpenAI}
	e := searchEnv(t, p, "")
	for _, stream := range []string{"false", "true"} {
		if r := e.post(chatPath, `{"model":"web","stream":`+stream+`,"messages":[{"role":"user","content":"q"}],"web_search_options":{}}`); r.status != 200 {
			t.Fatalf("%d %s", r.status, r.body)
		}
		if rec := e.rec.last(t); rec.WebSearchCalls != 1 || rec.Cost != 10_105_000 {
			t.Errorf("stream %s: searches %d cost %v", stream, rec.WebSearchCalls, rec.Cost)
		}
	}
}

// They search also when a request does not ask to; other models of the same
// provider do not.
func TestSearchModelsSearchUnasked(t *testing.T) {
	up := newFake(t, nil)
	p := newProvider("oai", "openai", map[string]string{"openai": up.srv.URL + "/v1"})
	p.WebSearch = &upstream.WebSearch{Adapter: upstream.SearchOpenAI}
	var tracker *budget.Tracker
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{
		newRoute("web", routing.StrategyPriority, target("oai", "gpt-5-search-api", 0, 0)),
		newRoute("chat", routing.StrategyPriority, target("oai", "up-model", 0, 0)),
	}, withBudget(t, &tracker))
	rates := map[toll.Meter]toll.Rate{toll.InputTokens: 3 * toll.DollarPerMillion, toll.OutputTokens: 15 * toll.DollarPerMillion, toll.WebSearchCalls: 10_000 * toll.DollarPerMillion}
	e.prices.SetModels([]routing.Model{{Name: "gpt-5-search-api", Price: &toll.Price{Rates: rates}}, {Name: "up-model", Price: &toll.Price{Rates: rates}}})
	sub := e.dailyBudget(100 * toll.Dollar)
	var held toll.Amount
	up.handle = func(w http.ResponseWriter, r *http.Request, body []byte) {
		s, _ := tracker.Spent(r.Context(), sub, budget.Day)
		held = s.Reserved
		openAIUpstream(w, r, body)
	}
	for _, tc := range []struct {
		model, stream string
		searches      int64
	}{{"web", "false", 1}, {"web", "true", 1}, {"chat", "false", 0}} {
		if r := e.post(chatPath, `{"model":"`+tc.model+`","stream":`+tc.stream+`,"max_tokens":10,"messages":[{"role":"user","content":"q"}]}`); r.status != 200 {
			t.Fatalf("%d %s", r.status, r.body)
		}
		if rec := e.rec.last(t); rec.WebSearchCalls != tc.searches || rec.Cost != toll.Amount(tc.searches)*10_000_000+105_000 {
			t.Errorf("%s, stream %s: searches %d cost %v", tc.model, tc.stream, rec.WebSearchCalls, rec.Cost)
		}
		if (held >= 10_000_000) != (tc.searches > 0) {
			t.Errorf("%s, stream %s: held %v", tc.model, tc.stream, held)
		}
	}
}

// Mistral's dearer search is one too, whether the client or the provider's
// options choose it. The limit of a request that sets none goes where the
// Conversations API takes it.
func TestMistralPremiumSearch(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"object":"conversation.response","conversation_id":"c","outputs":[{"type":"tool.execution","name":"web_search_premium","arguments":"{}"},{"type":"message.output","content":[{"type":"text","text":"hi"}]}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	})
	p := newProvider("p", "mistral", map[string]string{"openai": up.srv.URL + "/v1"})
	for _, tc := range []struct {
		options map[string]jsontext.Value
		member  string
	}{
		{nil, `"weir_web_search":{"strategy":"premium"},"tools":[{"type":"function","function":{"name":"f"}}]`},
		{map[string]jsontext.Value{"tool": jsontext.Value(`"web_search_premium"`)}, `"weir_web_search":{}`},
	} {
		p.WebSearch = &upstream.WebSearch{Mode: upstream.WebSearchNative, Adapter: upstream.SearchMistral, Options: tc.options}
		var tracker *budget.Tracker
		e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("p", "up-model", 0, 0))}, withBudget(t, &tracker))
		searchPrice(e)
		e.data.Models = []routing.Model{{Name: "up-model", ContextWindow: 1 << 20, MaxOutputTokens: 1 << 20}}
		e.dailyBudget(10 * toll.Dollar)
		if r := e.post(chatPath, with(chatPath, tc.member)); r.status != 200 {
			t.Errorf("%s: %d %s", tc.member, r.status, r.body)
			continue
		}
		if _, body := up.request(); jsonText(body["tools"]) != `[{"type":"web_search_premium"}]` || dig(body, "completion_args", "max_tokens") != 32768.0 {
			t.Errorf("sent %s", jsonText(body))
		}
		if rec := e.rec.last(t); rec.WebSearchCalls != 1 {
			t.Errorf("searches %d", rec.WebSearchCalls)
		}
	}
}

// What a provider sent before the client left is counted whatever form it
// has: the input of custom tools, and answers beyond the first.
func TestInterruptedOutputIsCountedWhole(t *testing.T) {
	text := strings.Repeat("abcd", 500) // 500 tokens
	for name, events := range map[string][]string{
		"custom tool": {`data: {"id":"c","model":"up-model","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"t","type":"custom","custom":{"name":"f","input":"` + text + `"}}]}}]}`},
		"second choice": {`data: {"id":"c","model":"up-model","choices":[{"index":1,"delta":{"role":"assistant","content":"` + text + `"}}]}`,
			`data: {"id":"c","model":"up-model","choices":[{"index":0,"delta":{"role":"assistant","content":"word"}}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			e := openAIEnv(t, func(w http.ResponseWriter, r *http.Request, _ []byte) {
				writeSSE(w, events...)
				<-r.Context().Done()
			})
			e.leave(chatPath, `{"model":"chat","stream":true,"n":2,"messages":[{"role":"user","content":"hi"}]}`, events[len(events)-1][:30], 300*time.Millisecond)
			if rec := e.recorded(1); rec.OutputTokens < 500 || rec.CostStatus != usage.CostEstimated {
				t.Errorf("record %+v", rec)
			}
		})
	}
}
