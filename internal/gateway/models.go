package gateway

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"net/http"
	"time"

	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/provider"
	"github.com/luminyra/weir/internal/translate"
)

// models serves GET /v1/models and GET /v1beta/models: the routes the
// caller's key may use, in the format of the API the client speaks.
func (g *Gateway) models(w http.ResponseWriter, r *http.Request) {
	client := clientOpenAI
	switch {
	case r.URL.Path == "/v1beta/models":
		client = clientGemini
	case r.Header.Get("Anthropic-Version") != "":
		client = clientAnthropic
	}
	p, ok := g.authenticate(w, r, client.dialect)
	if !ok {
		return
	}
	var names []string
	var created []time.Time
	for _, rt := range g.State().Routes() {
		if p.Key.Allows(rt.Name) {
			names = append(names, rt.Name)
			created = append(created, rt.CreatedAt)
		}
	}
	var body any
	switch client.name {
	case core.DialectGemini:
		type model struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		}
		list := make([]model, len(names))
		for i, n := range names {
			list[i] = model{"models/" + n, n, []string{"generateContent", "streamGenerateContent", "countTokens"}}
		}
		body = map[string]any{"models": list}
	case core.DialectAnthropic:
		type model struct {
			Type        string `json:"type"`
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			CreatedAt   string `json:"created_at"`
		}
		list := make([]model, len(names))
		for i, n := range names {
			list[i] = model{"model", n, n, created[i].UTC().Format(time.RFC3339)}
		}
		page := map[string]any{"data": list, "has_more": false, "first_id": nil, "last_id": nil}
		if len(names) > 0 {
			page["first_id"], page["last_id"] = names[0], names[len(names)-1]
		}
		body = page
	default:
		type model struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			Created int64  `json:"created"`
			OwnedBy string `json:"owned_by"`
		}
		list := make([]model, len(names))
		for i, n := range names {
			list[i] = model{n, "model", created[i].Unix(), "weir"}
		}
		body = map[string]any{"object": "list", "data": list}
	}
	data, _ := json.Marshal(body)
	writeJSON(w, http.StatusOK, data)
}

// countTokens serves POST /v1/messages/count_tokens. A target with an
// Anthropic endpoint counts; otherwise weir estimates four bytes a token.
func (g *Gateway) countTokens(w http.ResponseWriter, r *http.Request) {
	d := clientAnthropic.dialect
	p, ok := g.authenticate(w, r, d)
	if !ok {
		return
	}
	body, ok := g.readBody(w, r, d)
	if !ok {
		return
	}
	info, err := translate.Peek(body)
	if err != nil || info.Model == "" {
		g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request needs a model", 0)
		return
	}
	st := g.State()
	rt, ok := st.Route(info.Model, g.o.AllowDirect || p.IsAdmin())
	if !ok || !p.Key.Allows(info.Model) {
		g.fail(w, d, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(info.Model)+" does not exist", 0)
		return
	}
	for _, c := range candidates(st, rt, core.DialectAnthropic, true) {
		if ok, _, _ := g.health.available(c); !ok {
			continue
		}
		upBody, err := translate.RewriteModel(body, c.target.Model)
		if err != nil {
			break
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, c.endpoint.URL(provider.OpCountTokens, c.target.Model, false), bytes.NewReader(upBody))
		if err != nil {
			break
		}
		g.headers(req, r, c, false)
		resp, err := c.up.Client.Do(req)
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		resp.Body.Close()
		if resp.StatusCode/100 == 2 {
			writeJSON(w, http.StatusOK, data)
			return
		}
	}
	data, _ := json.Marshal(map[string]int{"input_tokens": max(len(body)/4, 1)})
	writeJSON(w, http.StatusOK, data)
}

// countTokensGemini serves Gemini's countTokens with an estimate.
func (g *Gateway) countTokensGemini(w http.ResponseWriter, r *http.Request, model string) {
	d := clientGemini.dialect
	p, ok := g.authenticate(w, r, d)
	if !ok {
		return
	}
	body, ok := g.readBody(w, r, d)
	if !ok {
		return
	}
	if _, ok := g.State().Route(model, g.o.AllowDirect || p.IsAdmin()); !ok || !p.Key.Allows(model) {
		g.fail(w, d, translate.KindNotFound, http.StatusNotFound, "model "+strconvQuote(model)+" does not exist", 0)
		return
	}
	data, _ := json.Marshal(map[string]int{"totalTokens": max(len(body)/4, 1)})
	writeJSON(w, http.StatusOK, data)
}
