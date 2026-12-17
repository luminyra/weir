package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

const (
	chatGPTResponsesPath = "/v1/chatgpt/responses"
	chatGPTModelsPath    = "/v1/chatgpt/models"
	chatGPTBase          = "https://api.openai.com/v1"
)

func chatGPTCandidates(st *inference.State, rt *routing.Route, p *Principal) []inference.Candidate {
	return linkedCandidates(st, rt, p, upstream.PresetChatGPT, upstream.DialectResponses, chatGPTBase)
}

func linkedCandidates(st *inference.State, rt *routing.Route, p *Principal, preset, dialect, base string) []inference.Candidate {
	candidates := inference.Expand(st, rt, func(up *inference.Upstream, _ routing.Target) (upstream.Endpoint, bool) {
		e, ok := up.Endpoints[dialect]
		return e, ok && !up.Disabled && up.Preset == preset && e.Base == base
	})
	return slices.DeleteFunc(p.FilterProviders(candidates), func(c inference.Candidate) bool {
		if c.Cred == nil || c.Cred.Disabled {
			return true
		}
		grant, ok := upstream.ParseOAuthGrant(c.Cred.Secret)
		return !ok || grant.Owner != p.Member.ID || grant.ProviderPreset() != preset
	})
}

// selectChatGPTAccount requires an explicit choice when a member has linked
// more than one eligible billing account.
func selectChatGPTAccount(cands []inference.Candidate, choice string) ([]inference.Candidate, bool) {
	if choice != "" {
		cands = slices.DeleteFunc(cands, func(c inference.Candidate) bool {
			return !strings.EqualFold(c.Up.Name+":"+c.Label(), choice)
		})
		return cands, len(cands) != 0
	}
	if len(cands) > 1 {
		id := cands[0].Cred.ID
		for _, c := range cands[1:] {
			if c.Cred.ID != id {
				return nil, false
			}
		}
	}
	return cands, true
}

func (g *Gateway) chatGPTRequest(ctx context.Context, owner uuid.UUID, cand inference.Candidate, body []byte) (*http.Request, error) {
	var payload map[string]jsontext.Value
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	payload["store"] = jsontext.Value("false")
	payload["stream"] = jsontext.Value("true")
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	token, err := g.o.ChatGPTToken(ctx, cand.Cred.ID, owner)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatGPTBase+"/responses", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	return req, nil
}
