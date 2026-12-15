package providers

import (
	"context"
	"uuid"

	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// DisableProvider turns off a provider without credentials whose
// requests the upstream refused, alerts and makes every instance reload.
// It reports whether the provider was on.
func (s *Service) DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	changed, err := s.Repo.DisableProvider(ctx, id, reason)
	if err != nil || !changed {
		return changed, err
	}
	if p, err := s.Repo.Provider(ctx, id); err == nil {
		s.emit(ctx, alert.ProviderDisabledEvent(p.Name, reason))
	}
	return true, s.Changes.Spread(ctx)
}

// DisableCredential turns off a credential the upstream refused, alerts
// and makes every instance reload. It reports whether the credential was
// on.
func (s *Service) DisableCredential(ctx context.Context, provider, id uuid.UUID, reason string) (bool, error) {
	changed, err := s.Repo.DisableCredential(ctx, id, reason)
	if err != nil || !changed {
		return changed, err
	}
	if p, err := s.Repo.Provider(ctx, provider); err == nil {
		for _, c := range p.Credentials {
			if c.ID == id {
				s.emit(ctx, alert.CredentialDisabledEvent(p.Name, c.Label, reason))
			}
		}
	}
	return true, s.Changes.Spread(ctx)
}

// RecoverProvider turns on a provider that weir turned off once a probe
// succeeded, alerts and makes every instance reload.
func (s *Service) RecoverProvider(ctx context.Context, p upstream.Provider) (bool, error) {
	changed, err := s.Repo.EnableProvider(ctx, p.ID)
	if err != nil || !changed {
		return changed, err
	}
	s.emit(ctx, alert.ProviderRecoveredEvent(p.Name))
	return true, s.Changes.Spread(ctx)
}

// RecoverCredential turns on a credential that weir turned off once a
// probe succeeded, alerts and makes every instance reload.
func (s *Service) RecoverCredential(ctx context.Context, p upstream.Provider, c upstream.Credential) (bool, error) {
	changed, err := s.Repo.EnableCredential(ctx, c.ID)
	if err != nil || !changed {
		return changed, err
	}
	s.emit(ctx, alert.CredentialRecoveredEvent(p.Name, c.Label))
	return true, s.Changes.Spread(ctx)
}

func (s *Service) emit(ctx context.Context, e alert.Event) {
	if s.Alerts != nil {
		s.Alerts.Emit(ctx, e)
	}
}
