package weir

import (
	"context"
	"errors"
	"maps"

	"github.com/luminyra/weir/internal/adapter/chatgpt"
	"github.com/luminyra/weir/internal/adapter/claude"
	"github.com/luminyra/weir/internal/adapter/grok"
	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway"
)

// quotaAuth returns how the quota poller reads a linked account: with the
// grant's current access token, refreshed under the same row lock as the
// gateway's requests take, so that a read never spends a refresh token
// a request needs.
func quotaAuth(cfg *config.Config, st *persistence.Store) func(context.Context, inference.Candidate) (upstream.QuotaAuth, error) {
	var claudeFlow *claude.Flow
	if g := cfg.Gateway; g.ClaudeClientID != "" {
		claudeFlow = claude.New(g.ClaudeClientID, g.ClaudeClientSecret)
	}
	grokFlow := &grok.Flow{}
	return func(ctx context.Context, c inference.Candidate) (upstream.QuotaAuth, error) {
		grant, ok := upstream.ParseOAuthGrant(c.Secret())
		if !ok || c.Cred == nil {
			return upstream.QuotaAuth{Token: c.Secret()}, nil
		}
		var token string
		var err error
		switch grant.ProviderPreset() {
		case upstream.PresetChatGPT:
			token, err = st.LinkedToken(ctx, c.Cred.ID, grant.Owner, upstream.PresetChatGPT, chatgpt.Refresh)
		case upstream.PresetClaude:
			if claudeFlow == nil {
				return upstream.QuotaAuth{}, errors.New("the Claude OAuth client is not configured")
			}
			token, err = st.LinkedToken(ctx, c.Cred.ID, grant.Owner, upstream.PresetClaude, claudeFlow.Refresh)
		case upstream.PresetGrok:
			var g upstream.OAuthGrant
			g, err = st.SharedToken(ctx, c.Cred.ID, upstream.PresetGrok, gateway.SharedAhead,
				func(ctx context.Context, g upstream.OAuthGrant) (upstream.OAuthGrant, error) {
					return grokFlow.Refresh(ctx, c.Up.Client, g)
				})
			token = g.Access
		default:
			return upstream.QuotaAuth{}, errors.New("no quota reader for this linked account")
		}
		if err != nil {
			return upstream.QuotaAuth{}, err
		}
		auth := upstream.QuotaAuth{Token: token}
		if grant.ProviderPreset() == upstream.PresetGrok {
			// The chat proxy refuses a request without the Grok CLI's
			// headers; the provider's own override them, as for requests.
			auth.Headers = maps.Clone(upstream.GrokHeaders)
			maps.Copy(auth.Headers, c.Up.Headers)
		}
		return auth, nil
	}
}
