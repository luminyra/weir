package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/translate"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// CountHeader says how weir counted the tokens of a request: "upstream"
// when a provider's counting endpoint answered, "estimate" when weir
// guessed from the request size.
const CountHeader = "X-Weir-Token-Count"

// counting are the dialects whose APIs count tokens, in the order weir
// tries them after the client's own.
var counting = []string{upstream.DialectAnthropic, upstream.DialectGemini, upstream.DialectResponses}

// fieldsNotCounted are the generation settings a counting endpoint may
// refuse, by dialect.
var fieldsNotCounted = map[string][]string{
	upstream.DialectAnthropic: {"max_tokens", "stream", "temperature", "top_p", "top_k", "stop_sequences", "metadata", "service_tier"},
	upstream.DialectResponses: {"stream", "stream_options", "max_output_tokens", "temperature", "top_p", "store", "metadata", "service_tier", "include", "user", "background"},
}

func (g *Gateway) counter(c clientAPI) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { g.count(w, r, c, "") }
}

// count serves Anthropic's /v1/messages/count_tokens, Gemini's
// :countTokens and the Responses API's /v1/responses/input_tokens. It asks
// the first available target whose provider has a counting endpoint,
// preferring the client's own dialect, and translates the request when the
// dialects differ. Without one it estimates, at four bytes a token with
// a flat count for each image or other base64 blob. Either way
// CountHeader says which.
func (g *Gateway) count(w http.ResponseWriter, r *http.Request, c clientAPI, pathModel string) {
	p, ok := g.authenticate(w, r, c.dialect)
	if !ok {
		return
	}
	if m := g.o.Metrics; m != nil {
		m.counts.Add(r.Context(), 1)
	}
	if !g.limit(r.Context(), p.Key) {
		g.fail(w, c.dialect, translate.KindRateLimit, http.StatusTooManyRequests, "this key's request rate limit is exceeded", 10*time.Second)
		return
	}
	body, status := g.readBody(w, r, c.dialect)
	if status != 0 {
		return
	}
	// Token counting ignores weir's web search extension.
	if _, b, err := websearch.Detect(body, c.dialect); err == nil {
		body = b
	}
	model := pathModel
	if c.name == upstream.DialectGemini {
		// countTokens takes the contents, or a whole generateContent
		// request.
		var wrapped struct {
			Request jsontext.Value `json:"generateContentRequest"`
		}
		if json.Unmarshal(body, &wrapped) == nil && len(wrapped.Request) > 0 {
			body = wrapped.Request
		}
	} else {
		info, err := translate.Peek(body)
		if err != nil || info.Model == "" {
			g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, "the request needs a model", 0)
			return
		}
		model = info.Model
	}
	st := g.State()
	rt, ok := st.RouteFor(model, g.o.AllowDirect || p.IsAdmin(), routing.KindChat)
	if !ok || !p.Allows(model) {
		g.fail(w, c.dialect, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
		return
	}
	rt, ok = st.SelectAccount(rt, r.Header.Get("X-Weir-Account"))
	if !ok {
		g.fail(w, c.dialect, translate.KindInvalidRequest, http.StatusBadRequest, accountRequired, 0)
		return
	}
	if !p.AllowsRoute(st, rt) {
		g.fail(w, c.dialect, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
		return
	}
	// A counting request leaves no usage record, but its text goes to the
	// provider as well.
	policies, ok := g.contentPolicies(w, c.dialect, st, p, rt, &usage.Record{})
	if !ok {
		return
	}
	if body, ok = policies.checkBody(r.Context(), w, c.dialect, body); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	order := append([]string{c.name}, counting...)
	for _, t := range st.Leaves(rt) {
		if ctx.Err() != nil {
			break
		}
		up, ok := st.Upstream(t.Provider)
		if !ok || up.Preset == upstream.PresetCodex || upstream.BrowserLinked(up.Preset) || !p.Application.AllowsProvider(up.ID) {
			continue
		}
		for _, d := range order {
			e, ok := up.Endpoints[d]
			if !ok || (d == c.name && !isCounting(d)) || !e.Serves(t.Model) || g.o.Wire.URL(e, upstream.OpCountTokens, t.Model, false) == "" {
				continue
			}
			cand, ok := g.firstAvailable(inference.Credentials(up, t, e))
			if !ok {
				break
			}
			if n, ok := g.countUpstream(r, cand, c, body); ok {
				g.writeCount(w, c, n, "upstream")
				return
			}
			break // one endpoint per target
		}
	}
	g.writeCount(w, c, estimateTokens(body), "estimate")
}

func isCounting(d string) bool {
	return slices.Contains(counting, d)
}

// countUpstream asks one target's counting endpoint.
func (g *Gateway) countUpstream(r *http.Request, cand inference.Candidate, c clientAPI, body []byte) (int, bool) {
	upD := translate.For(cand.Endpoint.Dialect, cand.Endpoint.Compat)
	upBody, err := translate.Request(body, c.dialect, upD, cand.Target.Model, 1, false, cand.Endpoint.Passthrough)
	if err != nil {
		return 0, false
	}
	if upBody, err = countRequest(upBody, cand.Endpoint, cand.Target.Model); err != nil {
		return 0, false
	}
	ctx, release, err := g.holdCredential(r.Context(), cand, time.Time{})
	if err != nil || release == nil {
		return 0, false
	}
	defer release()
	resp, err := g.call(ctx, r, cand, upstream.OpCountTokens, upBody)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if resp.StatusCode/100 != 2 {
		return 0, false
	}
	var out struct {
		InputTokens *int `json:"input_tokens"`
		TotalTokens *int `json:"totalTokens"`
	}
	if json.Unmarshal(data, &out, json.RejectUnknownMembers(false)) != nil {
		return 0, false
	}
	switch {
	case out.InputTokens != nil:
		return *out.InputTokens, true
	case out.TotalTokens != nil:
		return *out.TotalTokens, true
	}
	return 0, false
}

// countRequest shapes a translated generation request for a counting
// endpoint: without the settings it refuses, and for Gemini wrapped as
// the generateContentRequest that names the model, except on Vertex AI,
// which counts a bare request.
func countRequest(body []byte, ep upstream.Endpoint, model string) ([]byte, error) {
	var m map[string]jsontext.Value
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	for _, f := range fieldsNotCounted[ep.Dialect] {
		delete(m, f)
	}
	if ep.Dialect == upstream.DialectGemini && ep.Platform != upstream.PlatformVertex {
		name, _ := json.Marshal("models/" + model)
		m["model"] = name
		inner, err := json.Marshal(m, json.Deterministic(true))
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]jsontext.Value{"generateContentRequest": inner})
	}
	return json.Marshal(m, json.Deterministic(true))
}

// writeCount answers in the client's dialect.
func (g *Gateway) writeCount(w http.ResponseWriter, c clientAPI, n int, how string) {
	var body []byte
	switch c.name {
	case upstream.DialectGemini:
		body = []byte(`{"totalTokens":` + strconv.Itoa(n) + `}`)
	case upstream.DialectResponses:
		body = []byte(`{"object":"response.input_tokens","input_tokens":` + strconv.Itoa(n) + `}`)
	default:
		body = []byte(`{"input_tokens":` + strconv.Itoa(n) + `}`)
	}
	w.Header().Set(CountHeader, how)
	writeJSON(w, http.StatusOK, body)
}

// firstAvailable returns the first of cands that may take a request.
func (g *Gateway) firstAvailable(cands []inference.Candidate) (inference.Candidate, bool) {
	for _, c := range cands {
		if ok, _, _ := g.health.Available(c); ok {
			return c, true
		}
	}
	return inference.Candidate{}, false
}
