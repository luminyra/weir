package providers

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// LinkShared stores Grant, a shared sign-in such as a Grok subscription's
// linked by device authorization, as a credential of the provider with
// ID Provider, with the label and pacing Change sets; its secret and
// state come from the grant. Without a label it is the next "key-N".
type LinkShared struct {
	changes.Actor
	Provider uuid.UUID
	Change   CredentialChange
	Grant    upstream.OAuthGrant
}

type linkShared struct{ s *Service }

func (h linkShared) Handle(ctx context.Context, in LinkShared) (upstream.Credential, error) {
	p, err := h.s.Repo.Provider(ctx, in.Provider)
	if err != nil {
		return upstream.Credential{}, err
	}
	if p.Preset != upstream.PresetGrok || in.Grant.ProviderPreset() != p.Preset || in.By.Member != in.Grant.Owner {
		return upstream.Credential{}, domain.Invalid("provider", "authorization does not match the provider or member")
	}
	encoded, err := json.Marshal(in.Grant)
	if err != nil {
		return upstream.Credential{}, err
	}
	ch := in.Change
	ch.Secret, ch.Disabled, ch.DisabledReason = nil, nil, nil
	c := upstream.Credential{ProviderID: p.ID, Label: fmt.Sprintf("key-%d", len(p.Credentials)+1)}
	ch.apply(&c, in.By)
	c.Secret = string(encoded)
	if err := c.Validate(); err != nil {
		return upstream.Credential{}, err
	}
	if err := h.s.Repo.CreateCredential(ctx, &c); err != nil {
		return upstream.Credential{}, err
	}
	changes.Raise(ctx, in.By, "create", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label,
		"subject": in.Grant.Subject, "max_concurrency": c.MaxConcurrency, "min_interval_ms": c.MinIntervalMillis})
	return c, nil
}
