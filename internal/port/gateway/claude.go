package gateway

import (
	"bytes"
	"context"
	"net/http"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

const (
	claudeBase         = "https://api.anthropic.com"
	claudeMessagesPath = "/v1/claude/messages"
	claudeModelsPath   = "/v1/claude/models"
)

func claudeCandidates(st *inference.State, rt *routing.Route, p *Principal) []inference.Candidate {
	return linkedCandidates(st, rt, p, upstream.PresetClaude, upstream.DialectAnthropic, claudeBase)
}

func (g *Gateway) claudeRequest(ctx context.Context, owner uuid.UUID, cand inference.Candidate, body []byte) (*http.Request, error) {
	token, err := g.o.ClaudeToken(ctx, cand.Cred.ID, owner)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeBase+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Anthropic-Version", "2026-10-21")
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}
