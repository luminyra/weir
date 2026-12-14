package gateway

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/provider"
	"github.com/luminyra/weir/internal/translate"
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

// Probe sends a minimal request for model to each of p's endpoints, or to
// the one of dialect when it is set, with the credential of an ID or
// label, or else the first enabled one. It neither counts usage nor
// changes the provider's health. client nil uses the provider's client in
// the current snapshot, or the default client.
func (g *Gateway) Probe(ctx context.Context, p core.Provider, credential, dialect, model string, client *http.Client) ([]ProbeResult, error) {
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
			return nil, core.Invalid("dialect", "the provider has no "+dialect+" endpoint")
		}
	}
	if client == nil {
		client = http.DefaultClient
		if up, ok := g.State().Upstream(p.Name); ok && up.Client != nil {
			client = up.Client
		}
	}
	names := make([]string, 0, len(eps))
	for d, ep := range eps {
		if d == dialect || dialect == "" && ep.Serves(model) {
			names = append(names, d)
		}
	}
	slices.Sort(names)
	out := make([]ProbeResult, 0, len(names))
	for _, d := range names {
		out = append(out, g.probeEndpoint(ctx, client, &p, cred, eps[d], model))
	}
	return out, nil
}

// chooseCredential returns the credential of pool with an ID or label,
// or with ref empty the first enabled one, or nil for an empty pool.
func chooseCredential(pool []core.Credential, ref string) (*core.Credential, error) {
	for i, c := range pool {
		if ref == "" && !c.Disabled || ref != "" && (c.ID.String() == ref || strings.EqualFold(c.Label, ref)) {
			return &pool[i], nil
		}
	}
	switch {
	case ref != "":
		return nil, core.Invalid("credential", "the provider has no credential "+ref)
	case len(pool) > 0:
		return &pool[0], nil
	}
	return nil, nil
}

// probeEndpoint sends the test request for model to one endpoint.
func (g *Gateway) probeEndpoint(ctx context.Context, client *http.Client, p *core.Provider, cred *core.Credential, ep provider.Endpoint, model string) ProbeResult {
	res := ProbeResult{Dialect: ep.Dialect, URL: ep.URL(provider.OpGenerate, model, false)}
	from := translate.For(core.DialectOpenAI, false)
	to := translate.For(ep.Dialect, ep.Compat)
	body, err := translate.Request([]byte(probeBody), from, to, model, 16, false)
	if err != nil {
		res.Error = "cannot build the request: " + err.Error()
		return res
	}
	start := g.o.now()
	res.Status, res.Output, res.Error = g.probeOne(ctx, client, p, cred, ep, body, from, to, model)
	res.Latency = g.o.now().Sub(start).Milliseconds()
	res.OK = res.Error == ""
	return res
}

func (g *Gateway) probeOne(ctx context.Context, client *http.Client, p *core.Provider, cred *core.Credential, ep provider.Endpoint,
	body []byte, from, to translate.Dialect, model string) (int, string, string) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	up := &Upstream{Provider: *p, Endpoints: map[string]provider.Endpoint{ep.Dialect: ep}, Client: client}
	c := candidate{up: up, target: core.Target{Provider: p.Name, Model: model}, endpoint: ep, cred: cred}
	resp, err := g.call(ctx, &http.Request{Header: http.Header{}}, c, provider.OpGenerate, body, false)
	if err != nil {
		return 0, "", err.Error()
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return resp.StatusCode, "", "cannot read the response: " + err.Error()
	}
	if resp.StatusCode/100 != 2 {
		_, msg := translate.Classify(resp.StatusCode, data, to)
		return resp.StatusCode, "", truncate(msg, 500)
	}
	reply, _, err := translate.Response(data, to, from, model)
	if err != nil {
		return resp.StatusCode, "", "cannot read the response: " + err.Error()
	}
	return resp.StatusCode, truncate(string(reply), 300), ""
}
