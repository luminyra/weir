package providers

import (
	"context"
	"encoding/json/v2"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// LinkOAuth stores Grant, the actor's own sign-in to a provider linked by
// browser authorization such as a ChatGPT plan, as a credential of the
// provider with ID Provider, sealed like every secret.
type LinkOAuth struct {
	changes.Actor
	Provider uuid.UUID
	Label    string
	Grant    upstream.OAuthGrant
}

type linkOAuth struct{ s *Service }

func (h linkOAuth) Handle(ctx context.Context, in LinkOAuth) (upstream.Credential, error) {
	p, err := h.s.Repo.Provider(ctx, in.Provider)
	if err != nil {
		return upstream.Credential{}, err
	}
	if !upstream.BrowserLinked(p.Preset) || p.Preset != in.Grant.ProviderPreset() || in.By.Member != in.Grant.Owner {
		return upstream.Credential{}, domain.Invalid("provider", "authorization does not match the provider or member")
	}
	encoded, err := json.Marshal(in.Grant)
	if err != nil {
		return upstream.Credential{}, err
	}
	c := upstream.Credential{ProviderID: p.ID, Label: in.Label, Secret: string(encoded)}
	if err := h.s.Repo.CreateCredential(ctx, &c); err != nil {
		return upstream.Credential{}, err
	}
	changes.Raise(ctx, in.By, "create", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label})
	return c, nil
}
