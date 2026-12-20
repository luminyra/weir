package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// CreateProxy adds Proxy to the pool, untested.
type CreateProxy struct {
	changes.Actor
	Proxy upstream.Proxy
}

type createProxy struct{ s *Service }

func (h createProxy) Handle(ctx context.Context, in CreateProxy) (upstream.Proxy, error) {
	p := in.Proxy
	p.ResetHealth()
	if err := h.s.Repo.CreateProxy(ctx, &p); err != nil {
		return upstream.Proxy{}, err
	}
	changes.Raise(ctx, in.By, "create", "proxy", p.ID.String(), map[string]any{"name": p.Name, "url": p.URL})
	return p, nil
}
