package gateway

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// passUpstream answers /embeddings and /rerank.
func passUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/embeddings"):
		writeBody(w, 200, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"model":"emb-up","usage":{"prompt_tokens":7,"total_tokens":7}}`)
	case strings.HasSuffix(r.URL.Path, "/rerank"):
		writeBody(w, 200, `{"results":[{"index":0,"relevance_score":0.9}],"meta":{"billed_units":{"search_units":1}}}`)
	default:
		writeBody(w, 404, `{"error":{"message":"not found"}}`)
	}
}

func kindRoute(name, kind string, targets ...routing.Target) routing.Route {
	rt := newRoute(name, routing.StrategyPriority, targets...)
	rt.Kind = kind
	return rt
}

func TestEmbeddings(t *testing.T) {
	up := newFake(t, passUpstream)
	chat := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"}),
		newProvider("c", "openai-compatible", map[string]string{"openai": chat.srv.URL + "/v1"}),
	}, []routing.Route{
		kindRoute("emb", routing.KindEmbedding, target("a", "emb-up", 0, 0)),
		newRoute("m", routing.StrategyPriority, target("c", "up-model", 0, 0)),
	})
	e.prices.SetModels([]routing.Model{{Name: "emb-up", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: toll.DollarPerMillion}}}})

	r := e.post("/v1/embeddings", `{"model":"emb","input":["hello","world"],"dimensions":2}`)
	if r.status != 200 || dig(r.json, "model") != "emb-up" || dig(r.json, "data", 0, "embedding", 1) != 0.2 {
		t.Fatalf("embeddings: %d %s", r.status, r.body)
	}
	req, sent := up.request()
	if req.URL.Path != "/v1/embeddings" || sent["model"] != "emb-up" || sent["dimensions"] != 2.0 || req.Header.Get("Authorization") != "Bearer sk-a" {
		t.Errorf("upstream got %s %v %v", req.URL.Path, sent, req.Header)
	}
	rec := e.rec.last(t)
	if rec.ClientDialect != "embedding" || rec.Route != "emb" || rec.Provider != "a" || rec.InputTokens != 7 || rec.Cost != 7000 || rec.Status != 200 {
		t.Errorf("record %+v", rec)
	}

	// Kinds do not mix: a chat route is no embedding model, nor the other way.
	r = e.post("/v1/embeddings", `{"model":"m","input":"x"}`)
	if r.status != 404 || dig(r.json, "error", "type") == nil {
		t.Errorf("chat route on embeddings: %d %s", r.status, r.body)
	}
	if r := e.post("/v1/chat/completions", `{"model":"emb","messages":[{"role":"user","content":"hi"}]}`); r.status != 404 {
		t.Errorf("embedding route on chat: %d %s", r.status, r.body)
	}
	r = e.do(http.MethodGet, "/v1/models", "", map[string]string{"Authorization": "Bearer " + e.key})
	if dig(r.json, "data", 0, "id") != "m" || dig(r.json, "data", 1) != nil {
		t.Errorf("models: %s", r.body)
	}

	// Bad requests.
	for body, status := range map[string]int{`[1]`: 400, `{"input":"x"}`: 400, `{"model":"nope","input":"x"}`: 404} {
		if r := e.post("/v1/embeddings", body); r.status != status {
			t.Errorf("%s: %d %s", body, r.status, r.body)
		}
	}
	// A direct route takes the kind of the API.
	r = e.do(http.MethodPost, "/v1/embeddings", `{"model":"a/emb-up","input":"x"}`, map[string]string{"Authorization": "Bearer " + e.admin})
	if r.status != 200 {
		t.Errorf("direct: %d %s", r.status, r.body)
	}
	// A key limited to other models is refused.
	k := e.keyRec
	k.Allowed = []string{"m"}
	e.setKey(k)
	if r := e.post("/v1/embeddings", `{"model":"emb","input":"x"}`); r.status != 403 {
		t.Errorf("not allowed: %d %s", r.status, r.body)
	}
}

func TestEmbeddingsFailoverAndErrors(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 503, `{"error":{"message":"busy"}}`)
	})
	up := newFake(t, passUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai-compatible", map[string]string{"openai": bad.srv.URL + "/v1"}),
		newProvider("b", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"}),
		newProvider("g", "gemini", nil),
	}, []routing.Route{
		kindRoute("emb", routing.KindEmbedding, target("a", "e1", 1, 0), target("b", "e2", 0, 0)),
		kindRoute("only-bad", routing.KindEmbedding, target("a", "e3", 0, 0)),
		kindRoute("gem", routing.KindEmbedding, target("g", "text-embedding-004", 0, 0)),
	})
	r := e.post("/v1/embeddings", `{"model":"emb","input":"x"}`)
	if r.status != 200 || e.rec.last(t).Provider != "b" || e.rec.last(t).Attempts != 2 {
		t.Fatalf("failover: %d %s %+v", r.status, r.body, e.rec.last(t))
	}
	// Answers without usage are estimated.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"data":[]}`) })
	if r := e.post("/v1/embeddings", `{"model":"emb","input":"x"}`); r.status != 200 || e.rec.last(t).InputTokens == 0 {
		t.Errorf("estimate: %d %+v", r.status, e.rec.last(t))
	}
	// Keep the upstream status but hide vendor-specific details from members.
	bad.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"error":{"message":"input too long","code":"vendor"}}`)
	})
	r = e.post("/v1/embeddings", `{"model":"only-bad","input":"x"}`)
	if r.status != 400 || dig(r.json, "error", "code") == "vendor" || strings.Contains(r.body, "input too long") {
		t.Errorf("upstream error: %d %s", r.status, r.body)
	}
	// Gemini has no OpenAI embeddings endpoint.
	if r := e.post("/v1/embeddings", `{"model":"gem","input":"x"}`); r.status != 400 || !strings.Contains(r.body, "embedding requests") {
		t.Errorf("gemini: %d %s", r.status, r.body)
	}
}

func TestRerank(t *testing.T) {
	up := newFake(t, passUpstream)
	voyage := newProvider("v", "voyage", map[string]string{"rerank": up.srv.URL + "/v1"})
	jina := newProvider("j", "jina", map[string]string{"rerank": up.srv.URL + "/v1"})
	chatOnly := newProvider("c", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{voyage, jina, chatOnly}, []routing.Route{
		kindRoute("rv", routing.KindRerank, target("v", "rerank-2", 0, 0)),
		kindRoute("rj", routing.KindRerank, target("j", "jina-reranker-v2", 0, 0)),
		kindRoute("rc", routing.KindRerank, target("c", "x", 0, 0)),
	})
	body := `{"model":"rv","query":"q","documents":["a","b"],"top_n":1,"return_documents":true}`
	r := e.post("/v1/rerank", body)
	if r.status != 200 || dig(r.json, "results", 0, "relevance_score") != 0.9 {
		t.Fatalf("rerank: %d %s", r.status, r.body)
	}
	req, sent := up.request()
	if req.URL.Path != "/v1/rerank" || sent["model"] != "rerank-2" || sent["top_k"] != 1.0 || sent["top_n"] != nil || sent["return_documents"] != true {
		t.Errorf("voyage got %s %v", req.URL.Path, sent)
	}
	if rec := e.rec.last(t); rec.ClientDialect != "rerank" || rec.UpstreamDialect != "rerank" || rec.InputTokens == 0 {
		t.Errorf("record %+v", rec)
	}
	if r := e.post("/v1/rerank", `{"model":"rj","query":"q","documents":["a"],"top_k":3}`); r.status != 200 {
		t.Fatalf("jina: %d %s", r.status, r.body)
	}
	if _, sent := up.request(); sent["top_n"] != 3.0 || sent["top_k"] != nil {
		t.Errorf("jina got %v", sent)
	}
	if r := e.post("/v1/rerank", `{"model":"rc","query":"q","documents":["a"]}`); r.status != 400 {
		t.Errorf("no rerank endpoint: %d %s", r.status, r.body)
	}
}

func TestPassthroughBudget(t *testing.T) {
	up := newFake(t, passUpstream)
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracker.Close() })
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{kindRoute("emb", routing.KindEmbedding, target("a", "emb-up", 0, 0)), kindRoute("free", routing.KindEmbedding, target("a", "unpriced", 0, 0))},
		func(o *Options) { o.Budget = tracker })
	e.prices.SetModels([]routing.Model{{Name: "emb-up", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1000 * toll.DollarPerMillion}}}})
	subject := spend.Subject(spend.SubjectMember, e.member.ID.String())
	e.setBudget(spend.Budget{Subject: subject, Limits: []spend.Limit{{Window: "day", Max: toll.Cent}}})
	e.apply()
	if r := e.post("/v1/embeddings", `{"model":"emb","input":"x"}`); r.status != 200 {
		t.Fatalf("first: %d %s", r.status, r.body)
	}
	spent, err := tracker.Spent(context.Background(), subject, budget.Day)
	if err != nil || spent.Spent != 7_000_000 || spent.Reserved != 0 {
		t.Errorf("spent %+v %v", spent, err)
	}
	if r := e.post("/v1/embeddings", `{"model":"free","input":"x"}`); r.status != 403 || e.rec.last(t).ErrorKind != "unpriced" {
		t.Errorf("unpriced: %d %s", r.status, r.body)
	}
	big := `{"model":"emb","input":"` + strings.Repeat("word ", 20000) + `"}`
	if r := e.post("/v1/embeddings", big); r.status != 429 || e.rec.last(t).ErrorKind != "budget" {
		t.Errorf("over budget: %d %s", r.status, r.body)
	}
}

func TestPassBodyAndTokens(t *testing.T) {
	fields := map[string]jsontext.Value{"model": jsontext.Value(`"x"`), "top_n": jsontext.Value(`2`), "top_k": jsontext.Value(`5`)}
	out, err := passBody(fields, "y", true)
	if err != nil || string(out) != `{"model":"y","top_k":5}` {
		t.Errorf("both set: %s %v", out, err)
	}
	for data, want := range map[string]int64{
		`{"usage":{"prompt_tokens":3,"total_tokens":4}}`: 3,
		`{"usage":{"total_tokens":4}}`:                   4,
		`{"meta":{"tokens":{"input_tokens":5}}}`:         5,
		`{"meta":{"billed_units":{"input_tokens":6}}}`:   6,
		`{"tokens":{"input_tokens":8}}`:                  8,
		`{"results":[]}`:                                 0,
		`not json`:                                       0,
	} {
		if n, _ := inputTokens([]byte(data)); n != want {
			t.Errorf("%s: %d, want %d", data, n, want)
		}
	}
}

func TestProbeKinds(t *testing.T) {
	up := newFake(t, passUpstream)
	p := newProvider("v", "voyage", map[string]string{"openai": up.srv.URL + "/v1", "rerank": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{
		kindRoute("emb", routing.KindEmbedding, target("v", "voyage-3", 0, 0)),
		kindRoute("rr", routing.KindRerank, target("v", "rerank-2", 0, 0)),
	})
	res, err := e.gw.Probe(t.Context(), p, "", "", "voyage-3", nil)
	if err != nil || len(res) != 1 || !res[0].OK || !strings.HasSuffix(res[0].URL, "/embeddings") {
		t.Fatalf("embedding probe: %+v %v", res, err)
	}
	res, err = e.gw.Probe(t.Context(), p, "", "", "rerank-2", nil)
	if err != nil || len(res) != 1 || !res[0].OK || res[0].Dialect != "rerank" || res[0].Output == "" {
		t.Fatalf("rerank probe: %+v %v", res, err)
	}
	if _, sent := up.request(); sent["top_k"] != 1.0 {
		t.Errorf("rerank probe body %v", sent)
	}
	// An openai endpoint cannot rerank.
	res, _ = e.gw.Probe(t.Context(), p, "", "openai", "rerank-2", nil)
	if len(res) != 1 || res[0].OK || !strings.Contains(res[0].Error, "rerank requests") {
		t.Errorf("forced rerank: %+v", res)
	}
	if probeOp(routing.KindChat, upstream.Endpoint{Dialect: "openai"}) != upstream.OpGenerate {
		t.Error("chat op")
	}
	// The prober tests a target with a request of its route's kind.
	pr := e.gw.NewProber(ProberOptions{})
	up2, _ := e.gw.State().Upstream("v")
	if err := pr.probeTarget(t.Context(), up2, "voyage-3", routing.KindEmbedding, nil); err != nil {
		t.Errorf("probe embedding target: %v", err)
	}
	if err := pr.probeTarget(t.Context(), up2, "rerank-2", routing.KindRerank, nil); err != nil {
		t.Errorf("probe rerank target: %v", err)
	}
}

// decisionsAnswer is a Decisions API answer with a refusal, and cache
// reads and writes inside its input tokens.
const decisionsAnswer = `{"answers":[` +
	`{"type":"predicate","name":"on_topic","probability":0.92},` +
	`{"type":"choice","name":"tone","choice":"warm","probabilities":[{"value":"warm","probability":0.8},{"value":"cold","probability":0.2}],"confidence":0.8},` +
	`{"type":"score","name":"quality","score":1.6,"probabilities":[{"value":0,"label":"low","probability":0.1},{"value":1,"label":"mid","probability":0.2},{"value":2,"label":"high","probability":0.7}],"confidence":0.7},` +
	`{"type":"refusal","name":"secret"}],` +
	`"usage":{"input_tokens":5000,"input_tokens_details":{"cached_tokens":3000,"cache_write_tokens":1000}}}`

// decisionsUpstream answers /decisions.
func decisionsUpstream(w http.ResponseWriter, r *http.Request, _ []byte) {
	if !strings.HasSuffix(r.URL.Path, "/decisions") {
		writeBody(w, 404, `{"error":{"message":"not found"}}`)
		return
	}
	writeBody(w, 200, decisionsAnswer)
}

const decideBody = `{"model":"decide","input":[{"role":"user","content":[{"type":"input_json","data":{"a":1}}]}],` +
	`"questions":[{"type":"predicate","name":"on_topic","instructions":"Is it on topic?"}],"prompt_cache_key":"k1"}`

func TestDecisions(t *testing.T) {
	up := newFake(t, decisionsUpstream)
	chat := newFake(t, openAIUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("o", "openai", map[string]string{"decisions": up.srv.URL + "/v1", "openai": chat.srv.URL + "/v1"}),
		newProvider("c", "openai-compatible", map[string]string{"openai": chat.srv.URL + "/v1"}),
	}, []routing.Route{
		newRoute("decide", routing.StrategyPriority, target("o", "gpt-6-luna", 0, 0)),
		newRoute("chat-only", routing.StrategyPriority, target("c", "up-model", 0, 0)),
		kindRoute("emb", routing.KindEmbedding, target("c", "emb-up", 0, 0)),
	})
	e.prices.SetModels([]routing.Model{{Name: "gpt-6-luna", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
		toll.InputTokens: toll.DollarPerMillion / 10, toll.CacheReadTokens: toll.DollarPerMillion / 100,
		toll.CacheWrite5mTokens: toll.DollarPerMillion / 8, toll.OutputTokens: toll.DollarPerMillion / 2,
	}}}})

	r := e.post("/v1/decisions", decideBody)
	if r.status != 200 || r.body != decisionsAnswer {
		t.Fatalf("decisions: %d %s", r.status, r.body)
	}
	if r.header.Get("X-Request-Id") == "" {
		t.Error("no X-Request-Id")
	}
	req, sent := up.request()
	if req.URL.Path != "/v1/decisions" || req.Header.Get("Authorization") != "Bearer sk-o" || sent["model"] != "gpt-6-luna" ||
		sent["prompt_cache_key"] != "k1" || dig(sent, "input", 0, "content", 0, "data", "a") != 1.0 ||
		dig(sent, "questions", 0, "name") != "on_topic" {
		t.Errorf("upstream got %s %v %v", req.URL.Path, sent, req.Header)
	}
	rec := e.rec.last(t)
	// 1000 uncached at $0.10, 3000 read at $0.01 and 1000 written at
	// $0.125 per million: 100,000 + 30,000 + 125,000 nano-dollars.
	if rec.ClientDialect != "decisions" || rec.UpstreamDialect != "decisions" || rec.Route != "decide" || rec.Provider != "o" ||
		rec.UpstreamModel != "gpt-6-luna" || rec.InputTokens != 1000 || rec.CacheReadTokens != 3000 || rec.CacheWrite5m != 1000 ||
		rec.OutputTokens != 0 || rec.Cost != 255000 || rec.Unpriced || rec.Status != 200 {
		t.Errorf("record %+v", rec)
	}

	// Only providers with a decisions endpoint serve it.
	if r := e.post("/v1/decisions", strings.Replace(decideBody, `"decide"`, `"chat-only"`, 1)); r.status != 400 ||
		!strings.Contains(r.body, "decision requests") || chat.calls.Load() != 0 {
		t.Errorf("no decisions endpoint: %d %s", r.status, r.body)
	}
	// Decisions take chat routes only.
	if r := e.post("/v1/decisions", strings.Replace(decideBody, `"decide"`, `"emb"`, 1)); r.status != 404 {
		t.Errorf("embedding route: %d %s", r.status, r.body)
	}
	// Bad requests.
	for body, status := range map[string]int{`[1]`: 400, `{"questions":[]}`: 400, `{"model":"nope","questions":[]}`: 404} {
		if r := e.post("/v1/decisions", body); r.status != status {
			t.Errorf("%s: %d %s", body, r.status, r.body)
		}
	}
	// A key limited to other models is refused.
	k := e.keyRec
	k.Allowed = []string{"chat-only"}
	e.setKey(k)
	if r := e.post("/v1/decisions", decideBody); r.status != 403 {
		t.Errorf("not allowed: %d %s", r.status, r.body)
	}
	// Without a key.
	if r := e.do(http.MethodPost, "/v1/decisions", decideBody, nil); r.status != 401 {
		t.Errorf("no key: %d %s", r.status, r.body)
	}
}

func TestDecisionsFailoverAndErrors(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 503, `{"error":{"message":"busy"}}`)
	})
	up := newFake(t, decisionsUpstream)
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai", map[string]string{"decisions": bad.srv.URL + "/v1"}),
		newProvider("b", "openai", map[string]string{"decisions": up.srv.URL + "/v1"}),
		newProvider("c", "openai", map[string]string{"decisions": bad.srv.URL + "/v1"}),
	}, []routing.Route{
		newRoute("decide", routing.StrategyPriority, target("a", "gpt-6-luna", 1, 0), target("b", "gpt-6-luna", 0, 0)),
		newRoute("only-bad", routing.StrategyPriority, target("c", "gpt-6-luna", 0, 0)),
	})
	r := e.post("/v1/decisions", decideBody)
	if rec := e.rec.last(t); r.status != 200 || rec.Provider != "b" || rec.Attempts != 2 {
		t.Fatalf("failover: %d %s %+v", r.status, r.body, rec)
	}
	// An answer without usage is estimated.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"answers":[]}`) })
	if r := e.post("/v1/decisions", decideBody); r.status != 200 || e.rec.last(t).InputTokens == 0 || e.rec.last(t).CacheReadTokens != 0 {
		t.Errorf("estimate: %d %+v", r.status, e.rec.last(t))
	}
	// An upstream 400 keeps its status in OpenAI's error shape, without
	// the vendor's details.
	bad.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"error":{"message":"too many questions","type":"invalid_request_error","code":"vendor"}}`)
	})
	r = e.post("/v1/decisions", strings.Replace(decideBody, `"decide"`, `"only-bad"`, 1))
	if r.status != 400 || dig(r.json, "error", "type") == nil || dig(r.json, "error", "code") == "vendor" || strings.Contains(r.body, "too many questions") {
		t.Errorf("upstream error: %d %s", r.status, r.body)
	}
	if rec := e.rec.last(t); rec.Status != 400 || rec.ClientDialect != "decisions" {
		t.Errorf("error record %+v", rec)
	}
}

// A paced credential paces decisions as it paces chat.
func TestDecisionsPaced(t *testing.T) {
	up := newFake(t, decisionsUpstream)
	p := newProvider("o", "openai", map[string]string{"decisions": up.srv.URL + "/v1"})
	p.Credential = ""
	p.Credentials = []upstream.Credential{{ID: uuid.NewV7(), ProviderID: p.ID, Label: "default", Secret: "sk-o", MinIntervalMillis: 60000}}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("decide", routing.StrategyPriority, target("o", "gpt-6-luna", 0, 0))})
	if r := e.post("/v1/decisions", decideBody); r.status != 200 {
		t.Fatalf("first %d %s", r.status, r.body)
	}
	if r := e.post("/v1/decisions", decideBody); r.status != 429 || e.rec.last(t).ErrorKind != "credential_pace" || up.calls.Load() != 1 {
		t.Errorf("second %d %s %s", r.status, r.body, e.rec.last(t).ErrorKind)
	}
}

// A provider's proxy carries its decisions requests.
func TestDecisionsProxy(t *testing.T) {
	var via atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		via.Store(r.URL.String())
		writeBody(w, 200, decisionsAnswer)
	}))
	t.Cleanup(proxy.Close)
	p := newProvider("o", "openai", map[string]string{"decisions": "http://openai.invalid/v1"})
	p.Proxy = "http://proxy.invalid:8080"
	rt := newRoute("decide", routing.StrategyPriority, target("o", "gpt-6-luna", 0, 0))
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{rt})
	proxyURL, _ := url.Parse(proxy.URL)
	e.gw.Apply(inference.Build(e.data, testWire, func(set string) (*http.Client, error) {
		if set != p.Proxy {
			return nil, fmt.Errorf("proxy %q", set)
		}
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}, nil
	}))
	if r := e.post("/v1/decisions", decideBody); r.status != 200 || via.Load() != "http://openai.invalid/v1/decisions" {
		t.Errorf("proxied: %d %s via %v", r.status, r.body, via.Load())
	}
}

func TestDecisionsUsage(t *testing.T) {
	for data, want := range map[string]translate.Usage{
		`{"usage":{"input_tokens":50}}`: {Input: 50},
		`{"usage":{"input_tokens":50,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":10}}}`: {Input: 20, CacheRead: 20, CacheWrite5m: 10},
		`{"usage":{"input_tokens":5,"input_tokens_details":{"cached_tokens":20}}}`:                          {CacheRead: 20},
	} {
		if got, ok := decisionsUsage([]byte(data)); !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", data, got, ok, want)
		}
	}
	for _, data := range []string{`{"answers":[]}`, `{"usage":{"input_tokens":0}}`, `not json`} {
		if _, ok := decisionsUsage([]byte(data)); ok {
			t.Errorf("%s: usage read", data)
		}
	}
}

func TestProbeDecisions(t *testing.T) {
	up := newFake(t, decisionsUpstream)
	chat := newFake(t, openAIUpstream)
	responses := newFake(t, responsesSearchUpstream)
	p := newProvider("o", "openai", map[string]string{
		"decisions": up.srv.URL + "/v1",
		"openai":    chat.srv.URL + "/v1",
		"responses": responses.srv.URL + "/v1",
	})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("decide", routing.StrategyPriority, target("o", "gpt-6-luna", 0, 0))})
	// Testing every endpoint leaves the decisions endpoint out.
	res, err := e.gw.Probe(t.Context(), p, "", "", "up-model", nil)
	if err != nil || len(res) != 2 || !res[0].OK || !res[1].OK || res[0].Dialect != "openai" || res[1].Dialect != "responses" {
		t.Fatalf("all endpoints: %+v %v", res, err)
	}
	if chat.calls.Load() != 1 || responses.calls.Load() != 1 || up.calls.Load() != 0 {
		t.Fatalf("probe calls: chat %d, responses %d, decisions %d", chat.calls.Load(), responses.calls.Load(), up.calls.Load())
	}
	res, err = e.gw.Probe(t.Context(), p, "", "decisions", "gpt-6-luna", nil)
	if err != nil || len(res) != 1 || !res[0].OK || !strings.HasSuffix(res[0].URL, "/decisions") || res[0].Output == "" {
		t.Fatalf("decisions probe: %+v %v", res, err)
	}
	if _, sent := up.request(); sent["model"] != "gpt-6-luna" || dig(sent, "questions", 0, "type") != "predicate" {
		t.Errorf("probe body %v", sent)
	}
	// The prober tests a provider that only decides with a decision.
	only := newProvider("d", "openai-compatible", map[string]string{"decisions": up.srv.URL + "/v1"})
	e = newEnv(t, []upstream.Provider{only}, []routing.Route{newRoute("decide", routing.StrategyPriority, target("d", "gpt-6-luna", 0, 0))})
	upD, _ := e.gw.State().Upstream("d")
	before := up.calls.Load()
	if err := e.gw.NewProber(ProberOptions{}).probeTarget(t.Context(), upD, "gpt-6-luna", routing.KindChat, nil); err != nil || up.calls.Load() != before+1 {
		t.Errorf("probe decisions target: %v", err)
	}
}
