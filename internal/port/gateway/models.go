package gateway

import (
	"encoding/json/v2"
	"net/http"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// models serves GET /v1/models, GET /v1beta/models and the model lists of
// the linked modes: the routes the caller's key may use, in the format of
// the API the client speaks.
func (g *Gateway) models(client clientAPI, m *mode) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		client := client
		if _, ok := m.enabled(g, w, client.dialect); !ok {
			return
		}
		if client.name != upstream.DialectGemini && r.Header.Get("Anthropic-Version") != "" {
			client = clientAnthropic
		}
		g.routeNames(w, r, client, m)
	}
}

// routeNames writes the routes that a mode has candidates for.
func (g *Gateway) routeNames(w http.ResponseWriter, r *http.Request, client clientAPI, m *mode) {
	p, ok := g.authenticate(w, r, client.dialect)
	if !ok {
		return
	}
	var names []string
	var created []time.Time
	st, gen := g.State(), &generation{r: r, caller: p, client: client.name}
	for _, rt := range st.Routes() {
		if !rt.Is(routing.KindChat) || !p.Allows(rt.Name) {
			continue
		}
		if len(m.candidates(st, rt, gen)) > 0 {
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
