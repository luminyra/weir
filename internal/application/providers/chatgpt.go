package providers

import (
	"context"
	"uuid"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// LinkOAuth stores the grant using the provider's sealed credential storage.
func (s *Service) LinkOAuth(ctx context.Context, actor access.Actor, providerID uuid.UUID, label string, grant upstream.OAuthGrant) (upstream.Credential, error) {
	c, err := s.commands().linkOAuth.Handle(ctx, LinkOAuth{By: actor, Provider: providerID, Label: label, Grant: grant})
	if err != nil {
		return upstream.Credential{}, err
	}
	c.Secret = ""
	return c, nil
}

// LinkShared stores a shared OAuth grant, such as a Grok subscription's
// linked by device authorization, as a credential of the provider with
// the change's label and pacing. Unlike [Service.LinkOAuth]'s, the
// grant serves every caller the provider's routes admit.
func (s *Service) LinkShared(ctx context.Context, actor access.Actor, providerID uuid.UUID, ch CredentialChange, grant upstream.OAuthGrant) (upstream.Credential, error) {
	c, err := s.commands().linkShared.Handle(ctx, LinkShared{By: actor, Provider: providerID, Change: ch, Grant: grant})
	if err != nil {
		return upstream.Credential{}, err
	}
	return s.shown(c), nil
}
