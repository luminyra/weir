package providers

import (
	"context"
	"fmt"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// CreateCredential adds a credential with the fields Change sets to the
// provider Ref names, by ID or name; without a label it is the next
// "key-N". Providers whose accounts are linked take no credential this
// way.
type CreateCredential struct {
	changes.Actor
	Ref    string
	Change CredentialChange
}

type createCredential struct{ s *Service }

func (h createCredential) Handle(ctx context.Context, in CreateCredential) (upstream.Credential, error) {
	p, err := h.s.provider(ctx, in.Ref)
	if err != nil {
		return upstream.Credential{}, err
	}
	if p.Preset == upstream.PresetCodex {
		return upstream.Credential{}, domain.Invalid("credential", "Codex uses the caller's ChatGPT sign-in")
	}
	if upstream.BrowserLinked(p.Preset) {
		return upstream.Credential{}, domain.Invalid("credential", "use browser authorization to link this account")
	}
	if p.Preset == upstream.PresetGrok {
		return upstream.Credential{}, domain.Invalid("credential", "link a Grok account by device authorization")
	}
	c := upstream.Credential{ProviderID: p.ID}
	if in.Change.Label == nil {
		c.Label = fmt.Sprintf("key-%d", len(p.Credentials)+1)
	}
	in.Change.apply(&c, in.By)
	if err := in.Change.stampBalance(&c, nil, h.s.now()); err != nil {
		return upstream.Credential{}, err
	}
	if err := h.s.Repo.CreateCredential(ctx, &c); err != nil {
		return upstream.Credential{}, err
	}
	changes.Raise(ctx, in.By, "create", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label, "max_concurrency": c.MaxConcurrency,
		"min_interval_ms": c.MinIntervalMillis, "search_min_interval_ms": c.SearchMinIntervalMillis,
		"price_rate": c.PriceRate, "spend_cap": c.SpendCap, "balance": c.Balance})
	return c, nil
}
