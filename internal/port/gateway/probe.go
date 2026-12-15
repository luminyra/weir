package gateway

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/translate"
)

// ProbeResult is the outcome of a test request to one provider endpoint.
type ProbeResult struct {
	Dialect string `json:"dialect"`
	URL     string `json:"url"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status,omitempty"`
	// Latency is the time to the full response, in milliseconds.
	Latency int64  `json:"latency_ms"`
	Error   string `json:"error,omitempty"`
	// Output is the start of the reply on success.
	Output string `json:"output,omitempty"`
}

// probeBody is the test request, in the OpenAI Chat dialect.
const probeBody = `{"model":"probe","max_tokens":16,"messages":[{"role":"user","content":"Reply with the word: pong"}]}`

// Probe sends a minimal request for model to each of p's endpoints that
// can serve it, or to the one of dialect when it is set: a chat
// completion, or an embedding or a rerank when a route of that kind sends
// p the model, with the credential of an ID or
// label, or else the first enabled one. It neither counts usage nor
// changes the provider's health. client nil uses the provider's client in
// the current snapshot, or the default client.
func (g *Gateway) Probe(ctx context.Context, p upstream.Provider, credential, dialect, model string, client *http.Client) ([]ProbeResult, error) {
	eps, err := provider.Endpoints(&p)
	if err != nil {
		return nil, err
	}
	cred, err := chooseCredential(p.Pool(), credential)
	if err != nil {
		return nil, err
	}
	if dialect != "" {
		if _, ok := eps[dialect]; !ok {
			return nil, domain.Invalid("dialect", "the provider has no "+dialect+" endpoint")
		}
	}
	if client == nil {
		client = http.DefaultClient
		if up, ok := g.State().Upstream(p.Name); ok && up.Client != nil {
			client = up.Client
		}
	}
	kind := g.State().kindOf(p.Name, model)
	names := make([]string, 0, len(eps))
	for d, ep := range eps {
		serves := ep.Serves(model) && (d == upstream.EndpointRerank) == (kind == routing.KindRerank) && ep.URL(probeOp(kind, ep), model, false) != ""
		if d == dialect || dialect == "" && serves {
			names = append(names, d)
		}
	}
	slices.Sort(names)
	out := make([]ProbeResult, 0, len(names))
	for _, d := range names {
		out = append(out, g.probeEndpoint(ctx, client, &p, cred, eps[d], model, kind))
	}
	return out, nil
}

// chooseCredential returns the credential of pool with an ID or label,
// or with ref empty the first enabled one, or nil for an empty pool.
func chooseCredential(pool []upstream.Credential, ref string) (*upstream.Credential, error) {
	for i, c := range pool {
		if ref == "" && !c.Disabled || ref != "" && (c.ID.String() == ref || strings.EqualFold(c.Label, ref)) {
			return &pool[i], nil
		}
	}
	switch {
	case ref != "":
		return nil, domain.Invalid("credential", "the provider has no credential "+ref)
	case len(pool) > 0:
		return &pool[0], nil
	}
	return nil, nil
}

// probeOp is the operation that tests an endpoint for a kind of route: a
// rerank endpoint only reranks.
func probeOp(kind string, ep provider.Endpoint) provider.Op {
	switch {
	case ep.Dialect == upstream.EndpointRerank || kind == routing.KindRerank:
		return provider.OpRerank
	case kind == routing.KindEmbedding:
		return provider.OpEmbed
	}
	return provider.OpGenerate
}

// probeEndpoint sends the test request for model to one endpoint.
func (g *Gateway) probeEndpoint(ctx context.Context, client *http.Client, p *upstream.Provider, cred *upstream.Credential, ep provider.Endpoint, model, kind string) ProbeResult {
	op := probeOp(kind, ep)
	res := ProbeResult{Dialect: ep.Dialect, URL: ep.URL(op, model, false)}
	if res.URL == "" {
		res.Error = "the endpoint cannot serve " + cmp.Or(kind, routing.KindChat) + " requests"
		return res
	}
	from := translate.For(upstream.DialectOpenAI, false)
	to := translate.For(ep.Dialect, ep.Compat)
	var body []byte
	var err error
	switch op {
	case provider.OpEmbed:
		body, err = passBody(map[string]jsontext.Value{"input": jsontext.Value(`"ping"`)}, model, false)
	case provider.OpRerank:
		body, err = passBody(map[string]jsontext.Value{
			"query": jsontext.Value(`"ping"`), "documents": jsontext.Value(`["pong"]`), "top_n": jsontext.Value(`1`),
		}, model, p.Preset == "voyage")
	default:
		body, err = translate.Request([]byte(probeBody), from, to, model, 16, false)
	}
	if err != nil {
		res.Error = "cannot build the request: " + err.Error()
		return res
	}
	start := g.o.now()
	res.Status, res.Output, res.Error = g.probeOne(ctx, client, p, cred, ep, op, body, from, to, model)
	res.Latency = g.o.now().Sub(start).Milliseconds()
	res.OK = res.Error == ""
	return res
}

func (g *Gateway) probeOne(ctx context.Context, client *http.Client, p *upstream.Provider, cred *upstream.Credential, ep provider.Endpoint,
	op provider.Op, body []byte, from, to translate.Dialect, model string) (int, string, string) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	up := &Upstream{Provider: *p, Endpoints: map[string]provider.Endpoint{ep.Dialect: ep}, Client: client}
	c := candidate{up: up, target: routing.Target{Provider: p.Name, Model: model}, endpoint: ep, cred: cred}
	resp, err := g.call(ctx, &http.Request{Header: http.Header{}}, c, op, body)
	if err != nil {
		return 0, "", err.Error()
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return resp.StatusCode, "", "cannot read the response: " + err.Error()
	}
	if op != provider.OpGenerate {
		to = errorDialect
	}
	if resp.StatusCode/100 != 2 {
		_, msg := translate.Classify(resp.StatusCode, data, to)
		return resp.StatusCode, "", truncate(msg, 500)
	}
	switch op {
	case provider.OpEmbed:
		return resp.StatusCode, "", ""
	case provider.OpRerank:
		return resp.StatusCode, truncate(string(data), 300), ""
	}
	reply, _, err := translate.Response(data, to, from, model)
	if err != nil {
		return resp.StatusCode, "", "cannot read the response: " + err.Error()
	}
	return resp.StatusCode, truncate(string(reply), 300), ""
}
