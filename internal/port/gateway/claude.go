package gateway

import (
	"bytes"
	"context"
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
)

const (
	claudeBase         = "https://api.anthropic.com"
	claudeMessagesPath = "/v1/claude/messages"
	claudeModelsPath   = "/v1/claude/models"
)

func claudeRequest(ctx context.Context, g *Gateway, gen *generation, cand inference.Candidate, rw rewritten) (*http.Request, error) {
	token, err := g.o.ClaudeToken(ctx, cand.Cred.ID, gen.caller.Member.ID)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeBase+"/v1/messages", bytes.NewReader(rw.body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Anthropic-Version", "2026-10-21")
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}
