package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// UpdateCredential sets the fields Change sets on the credential
// Credential, by ID or label, of the provider Ref names. The secret of a
// linked account cannot be set this way.
type UpdateCredential struct {
	changes.Actor
	Ref, Credential string
	Change          CredentialChange
}

type updateCredential struct{ s *Service }

func (h updateCredential) Handle(ctx context.Context, in UpdateCredential) (updated[upstream.Credential], error) {
	var none updated[upstream.Credential]
	p, c, err := h.s.credential(ctx, in.Ref, in.Credential)
	if err != nil {
		return none, err
	}
	wasDisabled := c.Disabled
	if (upstream.BrowserLinked(p.Preset) || p.Preset == upstream.PresetGrok) && in.Change.Secret != nil {
		return none, domain.Invalid("credential", "use browser authorization to link this account")
	}
	prevBalance := c.Balance
	in.Change.apply(&c, in.By)
	if err := in.Change.stampBalance(&c, prevBalance, h.s.now()); err != nil {
		return none, err
	}
	if err := h.s.Repo.UpdateCredential(ctx, &c); err != nil {
		return none, err
	}
	changes.Raise(ctx, in.By, "update", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label,
		"secret_changed": in.Change.Secret != nil, "disabled": c.Disabled, "max_concurrency": c.MaxConcurrency,
		"min_interval_ms": c.MinIntervalMillis, "search_min_interval_ms": c.SearchMinIntervalMillis,
		"price_rate": c.PriceRate, "spend_cap": c.SpendCap, "balance": c.Balance})
	return updated[upstream.Credential]{Value: c, Provider: p.Name, WasDisabled: wasDisabled}, nil
}
