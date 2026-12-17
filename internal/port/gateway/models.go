package gateway

import (
	"encoding/json/v2"
	"net/http"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// models serves GET /v1/models and GET /v1beta/models: the routes the
// caller's key may use, in the format of the API the client speaks.
func (g *Gateway) models(w http.ResponseWriter, r *http.Request) {
	client := clientOpenAI
	claude := r.URL.Path == claudeModelsPath
	if claude {
		client = clientAnthropic
		w.Header().Set("Cache-Control", "no-store")
		if g.o.ClaudeToken == nil {
			g.fail(w, client.dialect, translate.KindNotFound, http.StatusNotFound, "Claude OAuth is not enabled", 0)
			return
		}
	}
	chatGPT := r.URL.Path == chatGPTModelsPath
	if chatGPT {
		w.Header().Set("Cache-Control", "no-store")
		if g.o.ChatGPTToken == nil {
			g.fail(w, client.dialect, translate.KindNotFound, http.StatusNotFound, "ChatGPT Plan is not enabled", 0)
			return
		}
	}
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
	st := g.State()
	for _, rt := range st.Routes() {
		if !rt.Is(routing.KindChat) || !p.Allows(rt.Name) {
			continue
		}
		var cands []inference.Candidate
		if chatGPT {
			cands = chatGPTCandidates(st, rt, p)
		} else if claude {
			cands = claudeCandidates(st, rt, p)
		} else {
			cands = p.FilterProviders(inference.Candidates(st, rt, client.name, false))
		}
		if len(cands) > 0 {
			names = append(names, rt.Name)
			created = append(created, rt.CreatedAt)
		}
	}
	var body any
	switch client.name {
	case upstream.DialectGemini:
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
	case upstream.DialectAnthropic:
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
