package gateway

import (
	"context"
	"encoding/json/jsontext"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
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
