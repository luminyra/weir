package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// CreateProvider adds Provider with its credentials. What is disabled is
// noted as disabled by an admin. A provider linked by browser
// authorization starts without credentials.
type CreateProvider struct {
	changes.Actor
	Provider upstream.Provider
}

// Validate refuses credentials for a provider linked by browser
// authorization.
func (c CreateProvider) Validate() error {
	if upstream.BrowserLinked(c.Provider.Preset) && (c.Provider.Credential != "" || len(c.Provider.Credentials) != 0) {
		return domain.Invalid("credential", "use browser authorization to link this account")
	}
	return nil
}

type createProvider struct{ s *Service }

func (h createProvider) Handle(ctx context.Context, in CreateProvider) (upstream.Provider, error) {
	p := in.Provider
	p.Credentials = append([]upstream.Credential(nil), p.Credentials...) // a retry starts from the input
	p.DisabledBy = ""
	if p.Disabled {
		p.DisabledBy = upstream.DisabledAdmin
	}
	for i := range p.Credentials {
		c := &p.Credentials[i]
		c.DisabledBy, c.Spent, c.CappedUntil = "", "", nil
		if c.Disabled {
			c.DisabledBy = upstream.DisabledAdmin
		}
		if c.Balance != nil {
			b := *c.Balance
			if err := b.Validate(); err != nil {
				return upstream.Provider{}, err
			}
			b.Stamp(nil, h.s.now())
			c.Balance = &b
		}
	}
	if _, err := upstream.UnmaskProxy(p.Proxy, ""); err != nil {
		return upstream.Provider{}, err
	}
	if err := h.s.check(&p); err != nil {
		return upstream.Provider{}, err
	}
	if err := h.s.checkProxy(ctx, &p); err != nil {
		return upstream.Provider{}, err
	}
	if err := h.s.Repo.CreateProvider(ctx, &p); err != nil {
		return upstream.Provider{}, err
	}
	changes.Raise(ctx, in.By, "create", "provider", p.ID.String(), map[string]any{"name": p.Name, "preset": p.Preset, "credentials": len(p.Credentials), "models": len(p.Models)})
	return p, nil
}
