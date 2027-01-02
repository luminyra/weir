package gateway

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json/jsontext"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/audio"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// ProbeResult is the outcome of a test request to one provider endpoint.
type ProbeResult = providers.ProbeResult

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
	if p.Preset == upstream.PresetCodex {
		return nil, domain.Invalid("provider", "test this provider with a signed-in Codex client")
	}
	if upstream.BrowserLinked(p.Preset) {
		return nil, domain.Invalid("provider", "test this provider through a linked route using the linked member's key")
	}
	eps, err := g.o.Wire.Endpoints(&p)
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
	kind := g.State().KindOf(p.Name, model)
	names := make([]string, 0, len(eps))
	for d, ep := range eps {
		// A decisions endpoint serves only the Decisions API's model, which
		// no route kind names: it is tested only when asked for.
		serves := ep.Serves(model) && (d == upstream.EndpointRerank) == (kind == routing.KindRerank) && d != upstream.EndpointDecisions &&
			g.o.Wire.URL(ep, probeOp(kind, ep), model, false) != ""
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
// or with ref empty the first enabled one, or nil for an empty pool. It
// fails for one with a problem, whose secret there is none of to send.
func chooseCredential(pool []upstream.Credential, ref string) (*upstream.Credential, error) {
	usable := func(c *upstream.Credential) (*upstream.Credential, error) {
		if c.Problem != "" {
			return nil, domain.Invalid("credential", c.Label+": "+c.Problem)
		}
		return c, nil
	}
	for i, c := range pool {
		if ref == "" && !c.Disabled && c.Problem == "" || ref != "" && (c.ID.String() == ref || strings.EqualFold(c.Label, ref)) {
			return usable(&pool[i])
		}
	}
	switch {
	case ref != "":
		return nil, domain.Invalid("credential", "the provider has no credential "+ref)
	case len(pool) > 0:
		return usable(&pool[0])
	}
	return nil, nil
}

// probeOp is the operation that tests an endpoint for a kind of route: a
// rerank endpoint only reranks, and a decisions endpoint only decides.
func probeOp(kind string, ep upstream.Endpoint) upstream.Op {
	switch {
	case ep.Dialect == upstream.EndpointDecisions:
		return upstream.OpDecide
	case ep.Dialect == upstream.EndpointRerank || kind == routing.KindRerank:
		return upstream.OpRerank
	case kind == routing.KindEmbedding:
		return upstream.OpEmbed
	case kind == routing.KindTranscription:
		return upstream.OpTranscribe
	case kind == routing.KindSpeech:
		return upstream.OpSpeech
	case kind == routing.KindImage:
		return upstream.OpImage
	}
	return upstream.OpGenerate
}

// probeEndpoint sends the test request for model to one endpoint.
func (g *Gateway) probeEndpoint(ctx context.Context, client *http.Client, p *upstream.Provider, cred *upstream.Credential, ep upstream.Endpoint, model, kind string) ProbeResult {
	op := probeOp(kind, ep)
	res := ProbeResult{Dialect: ep.Dialect, URL: g.o.Wire.URL(ep, op, model, false)}
	if res.URL == "" {
		res.Error = "the endpoint cannot serve " + cmp.Or(kind, routing.KindChat) + " requests"
		return res
	}
	if op == upstream.OpImage {
		return g.probeImages(ctx, client, p, cred, ep, res)
	}
	from := translate.For(upstream.DialectOpenAI, false)
	to := translate.For(ep.Dialect, ep.Compat)
	var body []byte
	var form *formBody
	var err error
	switch op {
	case upstream.OpTranscribe:
		if ep.Transcription == upstream.TranscribeDashScope {
			clip := probeUpload(2 * time.Second) // it may refuse less than one
			body, _, err = dashScopeRequest(clip.files[0], audio.WAV, clip.fieldsJSON(model))
			break
		}
		clip := probeUpload(time.Second / 2)
		form, err = clip.body(clip.fieldsJSON(model))
	case upstream.OpSpeech:
		body, err = passBody(map[string]jsontext.Value{
			"input": jsontext.Value(`"ok"`), "voice": jsontext.Value(`"alloy"`), "response_format": jsontext.Value(`"mp3"`),
		}, model, false)
	case upstream.OpEmbed:
		body, err = passBody(map[string]jsontext.Value{"input": jsontext.Value(`"ping"`)}, model, false)
	case upstream.OpRerank:
		body, err = passBody(map[string]jsontext.Value{
			"query": jsontext.Value(`"ping"`), "documents": jsontext.Value(`["pong"]`), "top_n": jsontext.Value(`1`),
		}, model, p.Preset == "voyage")
	case upstream.OpDecide:
		body, err = passBody(map[string]jsontext.Value{
			"input":     jsontext.Value(`"ping"`),
			"questions": jsontext.Value(`[{"type":"predicate","name":"pong","instructions":"Does the input say ping?"}]`),
		}, model, false)
	default:
		body, err = translate.Request([]byte(probeBody), from, to, model, 16, false, nil)
	}
	if err != nil {
		res.Error = "cannot build the request: " + err.Error()
		return res
	}
	start := g.o.now()
	res.Status, res.Output, res.Error = g.probeOne(ctx, client, p, cred, ep, op, body, form, from, to, model)
	res.Latency = g.o.now().Sub(start).Milliseconds()
	res.OK = res.Error == ""
	return res
}

func (g *Gateway) probeOne(ctx context.Context, client *http.Client, p *upstream.Provider, cred *upstream.Credential, ep upstream.Endpoint,
	op upstream.Op, body []byte, form *formBody, from, to translate.Dialect, model string) (int, string, string) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	up := &inference.Upstream{Provider: *p, Endpoints: map[string]upstream.Endpoint{ep.Dialect: ep}, Client: client}
	c := inference.Candidate{Up: up, Target: routing.Target{Provider: p.Name, Model: model}, Endpoint: ep, Cred: cred}
	var resp *http.Response
	var err error
	if form != nil {
		var req *http.Request
		if req, err = g.formRequest(ctx, &http.Request{Header: http.Header{}}, c, op, form, false, nil); err == nil {
			resp, err = client.Do(req)
		}
	} else {
		resp, err = g.call(ctx, &http.Request{Header: http.Header{}}, c, op, body)
	}
	if err != nil {
		return 0, "", err.Error()
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return resp.StatusCode, "", "cannot read the response: " + err.Error()
	}
	if op != upstream.OpGenerate {
		to = errorDialect
	}
	if resp.StatusCode/100 != 2 {
		if op == upstream.OpTranscribe && ownTranscription(c) {
			_, data = dashScopeError(resp.StatusCode, data)
		}
		_, msg := translate.Classify(resp.StatusCode, data, to)
		return resp.StatusCode, "", truncate(msg, 500)
	}
	switch op {
	case upstream.OpEmbed, upstream.OpSpeech:
		return resp.StatusCode, "", ""
	case upstream.OpRerank, upstream.OpTranscribe, upstream.OpDecide:
		return resp.StatusCode, truncate(string(data), 300), ""
	}
	reply, _, err := translate.Response(data, to, from, model)
	if err != nil {
		return resp.StatusCode, "", "cannot read the response: " + err.Error()
	}
	return resp.StatusCode, truncate(string(reply), 300), ""
}

// probeImages tests an image endpoint without generating an image, which
// vendors bill at a price worth more than a test: it asks for the models
// list, which shows that the endpoint answers and takes the credential.
// Vendors without a list answer 404 or 405, which shows only the former.
func (g *Gateway) probeImages(ctx context.Context, client *http.Client, p *upstream.Provider, cred *upstream.Credential, ep upstream.Endpoint, res ProbeResult) ProbeResult {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res.URL = g.o.Wire.URL(ep, upstream.OpModels, "", false)
	up := &inference.Upstream{Provider: *p, Endpoints: map[string]upstream.Endpoint{ep.Dialect: ep}, Client: client}
	start := g.o.now()
	status, err := g.listModels(ctx, up, ep, cred)
	res.Status, res.Latency = status, g.o.now().Sub(start).Milliseconds()
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed || err != nil {
		if err = probeError(status, err); err != nil {
			res.Error = err.Error()
			return res
		}
	}
	res.OK, res.Output = true, "the endpoint answers; no image was generated"
	return res
}

// probeUpload is the upload that tests a transcription endpoint: silence
// that plays for d, as a 16 kHz WAV file.
func probeUpload(d time.Duration) *upload {
	const rate = 16000
	samples := int(d * rate / time.Second)
	wav := make([]byte, 44+2*samples)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(36+2*samples))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:], 1) // mono
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(2*samples))
	return &upload{fields: []formField{{"response_format", "json"}}, files: []*uploadFile{{field: "file", name: "probe.wav", contentType: "audio/wav", mem: wav, size: int64(len(wav))}}}
}
