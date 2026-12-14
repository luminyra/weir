package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"

	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/provider"
	"github.com/luminyra/weir/internal/translate"
)

// CountHeader says how weir counted the tokens of a request: "upstream"
// when a provider's counting endpoint answered, "estimate" when weir
// guessed from the request size.
const CountHeader = "X-Weir-Token-Count"

// counting are the dialects whose APIs count tokens, in the order weir
// tries them after the client's own.
var counting = []string{core.DialectAnthropic, core.DialectGemini, core.DialectResponses}

// fieldsNotCounted are the generation settings a counting endpoint may
// refuse, by dialect.
var fieldsNotCounted = map[string][]string{
	core.DialectAnthropic: {"max_tokens", "stream", "temperature", "top_p", "top_k", "stop_sequences", "metadata", "service_tier"},
	core.DialectResponses: {"stream", "stream_options", "max_output_tokens", "temperature", "top_p", "store", "metadata", "service_tier", "include", "user", "background"},
}

func (g *Gateway) counter(c clientAPI) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { g.count(w, r, c, "") }
}

// count serves Anthropic's /v1/messages/count_tokens, Gemini's
// :countTokens and the Responses API's /v1/responses/input_tokens. It asks
// the first available target whose provider has a counting endpoint,
// preferring the client's own dialect, and translates the request when the
// dialects differ. Without one it estimates four bytes a token. Either way
// CountHeader says which.
func (g *Gateway) count(w http.ResponseWriter, r *http.Request, c clientAPI, pathModel string) {
	p, ok := g.authenticate(w, r, c.dialect)
	if !ok {
		return
	}
	body, ok := g.readBody(w, r, c.dialect)
	if !ok {
		return
	}
	model := pathModel
	if c.name == core.DialectGemini {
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
	rt, ok := st.Route(model, g.o.AllowDirect || p.IsAdmin())
	if !ok || !p.Key.Allows(model) {
		g.fail(w, c.dialect, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
		return
	}
	order := append([]string{c.name}, counting...)
	for _, t := range rt.Targets {
		up, ok := st.Upstream(t.Provider)
		if !ok {
			continue
		}
		for _, d := range order {
			e, ok := up.Endpoints[d]
			if !ok || (d == c.name && !isCounting(d)) {
				continue
			}
			cand := candidate{up: up, target: t, endpoint: e}
			if ok, _, _ := g.health.available(cand); !ok {
				break
			}
			if n, ok := g.countUpstream(r, cand, c, body); ok {
				g.writeCount(w, c, n, "upstream")
				return
			}
			break // one endpoint per target
		}
	}
	g.writeCount(w, c, max(len(body)/4, 1), "estimate")
}

func isCounting(d string) bool {
	for _, c := range counting {
		if c == d {
			return true
		}
	}
	return false
}

// countUpstream asks one target's counting endpoint.
func (g *Gateway) countUpstream(r *http.Request, cand candidate, c clientAPI, body []byte) (int, bool) {
	upD := translate.For(cand.endpoint.Dialect, cand.endpoint.Compat)
	upBody, err := translate.Request(body, c.dialect, upD, cand.target.Model, 1, false)
	if err != nil {
		return 0, false
	}
	if upBody, err = countRequest(upBody, cand.endpoint.Dialect, cand.target.Model); err != nil {
		return 0, false
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, cand.endpoint.URL(provider.OpCountTokens, cand.target.Model, false), bytes.NewReader(upBody))
	if err != nil {
		return 0, false
	}
	g.headers(req, r, cand, false)
	resp, err := cand.up.Client.Do(req)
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
// the generateContentRequest that names the model.
func countRequest(body []byte, dialect, model string) ([]byte, error) {
	var m map[string]jsontext.Value
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	for _, f := range fieldsNotCounted[dialect] {
		delete(m, f)
	}
	if dialect == core.DialectGemini {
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
	case core.DialectGemini:
		body = []byte(`{"totalTokens":` + strconv.Itoa(n) + `}`)
	case core.DialectResponses:
		body = []byte(`{"object":"response.input_tokens","input_tokens":` + strconv.Itoa(n) + `}`)
	default:
		body = []byte(`{"input_tokens":` + strconv.Itoa(n) + `}`)
	}
	w.Header().Set(CountHeader, how)
	writeJSON(w, http.StatusOK, body)
}
