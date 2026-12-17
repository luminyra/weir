package providers

import (
	"context"
	"encoding/json/v2"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// LinkOAuth stores the grant using the provider's sealed credential storage.
func (s *Service) LinkOAuth(ctx context.Context, actor access.Actor, providerID uuid.UUID, label string, grant upstream.OAuthGrant) (upstream.Credential, error) {
	p, err := s.Repo.Provider(ctx, providerID)
	if err != nil {
		return upstream.Credential{}, err
	}
	if !upstream.BrowserLinked(p.Preset) || p.Preset != grant.ProviderPreset() || actor.Member != grant.Owner {
		return upstream.Credential{}, domain.Invalid("provider", "authorization does not match the provider or member")
	}
	encoded, err := json.Marshal(grant)
	if err != nil {
		return upstream.Credential{}, err
	}
	c := upstream.Credential{ProviderID: p.ID, Label: label, Secret: string(encoded)}
	if err := s.Repo.CreateCredential(ctx, &c); err != nil {
		return upstream.Credential{}, err
	}
	s.Changes.Record(ctx, actor, "create", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label})
	c.Secret = ""
	return c, nil
}
