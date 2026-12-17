package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

const (
	codexResponsesPath = "/v1/codex/responses"
	codexModelsPath    = "/v1/codex/models"
)

func isCodex(r *http.Request) bool {
	return r.URL.Path == codexResponsesPath || r.URL.Path == codexModelsPath
}

func (g *Gateway) requireCodexLogin(w http.ResponseWriter, r *http.Request) bool {
	auth := r.Header.Values("Authorization")
	if len(auth) == 1 {
		if token, ok := strings.CutPrefix(auth[0], "Bearer "); ok && token != "" && !strings.ContainsAny(token, " ,\t") && !strings.HasPrefix(token, KeyPrefix+"_") {
			return true
		}
	}
	g.fail(w, clientResponses.dialect, translate.KindAuthentication, http.StatusUnauthorized, "sign in with ChatGPT in your Codex client", 0)
	return false
}

func codexCandidates(st *inference.State, rt *routing.Route, p *Principal) []inference.Candidate {
	return p.FilterProviders(inference.Expand(st, rt, func(up *inference.Upstream, t routing.Target) (upstream.Endpoint, bool) {
		e, ok := up.Endpoints[upstream.DialectResponses]
		return e, ok && up.Preset == upstream.PresetCodex && e.Base == upstream.CodexBase && t.Model == rt.Name
	}))
}

// codexRequest builds a new HTTP request so gateway keys, cookies and headers
// from configured rewrites never accompany a user's ChatGPT credential.
func codexRequest(ctx context.Context, client *http.Request, method, path string, body []byte, stream bool) (*http.Request, error) {
	target := upstream.CodexBase + path
	if method == http.MethodGet {
		if version := client.URL.Query().Get("client_version"); version != "" {
			target += "?" + url.Values{"client_version": {version}}.Encode()
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"Authorization", "ChatGPT-Account-ID", "User-Agent", "Originator", "OpenAI-Beta", "Session-Id", "X-Codex-Turn-Metadata", "X-Codex-Turn-State"} {
		if v := client.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	return req, nil
}

func codexStatus(status int) int {
	if status >= 400 {
		return status
	}
	return http.StatusBadGateway
}

func codexError(status int) translate.Kind {
	kind, _ := translate.Classify(codexStatus(status), nil, clientResponses.dialect)
	return kind
}

func (g *Gateway) codexModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := clientResponses.dialect
	p, ok := g.authenticate(w, r, d)
	if !ok || !g.requireCodexLogin(w, r) {
		return
	}
	st := g.State()
	allowed := map[string]bool{}
	var provider *inference.Upstream
	for _, rt := range st.Routes() {
		if !rt.Is(routing.KindChat) || !p.Allows(rt.Name) {
			continue
		}
		for _, c := range codexCandidates(st, rt, p) {
			if !c.Up.Disabled {
				allowed[rt.Name] = true
				provider = c.Up
				break
			}
		}
	}
	if provider == nil {
		writeJSON(w, http.StatusOK, []byte(`{"models":[]}`))
		return
	}
	if !g.limit(r.Context(), p.Key) {
		g.fail(w, d, translate.KindRateLimit, http.StatusTooManyRequests, "this key's request rate limit is exceeded", 10*time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	req, err := codexRequest(ctx, r, http.MethodGet, "/models", nil, false)
	if err != nil {
		g.fail(w, d, translate.KindServer, http.StatusBadGateway, "cannot request the Codex model catalog", 0)
		return
	}
	client := &http.Client{Transport: provider.Client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		g.fail(w, d, translate.KindServer, http.StatusBadGateway, "cannot reach the Codex model catalog", 0)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if wait := res.Header.Get("Retry-After"); wait != "" {
			w.Header().Set("Retry-After", wait)
		}
		g.fail(w, d, codexError(res.StatusCode), codexStatus(res.StatusCode), "the upstream rejected the Codex catalog request", 0)
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err == nil && len(data) <= maxResponse {
		data, err = filterCodexModels(data, allowed)
		if err == nil {
			writeJSON(w, http.StatusOK, data)
			return
		}
	}
	g.fail(w, d, translate.KindServer, http.StatusBadGateway, "invalid Codex model catalog", 0)
}

func filterCodexModels(data []byte, allowed map[string]bool) ([]byte, error) {
	var catalog map[string]jsontext.Value
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, err
	}
	var models []jsontext.Value
	if err := json.Unmarshal(catalog["models"], &models); err != nil {
		return nil, err
	}
	visible := make([]jsontext.Value, 0, len(models))
	for _, entry := range models {
		var model struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(entry, &model); err != nil {
			return nil, err
		}
		if allowed[model.Slug] {
			visible = append(visible, entry)
		}
	}
	catalog["models"], _ = json.Marshal(visible)
	return json.Marshal(catalog)
}
