package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// UpdateProxy applies Patch to the pool proxy Ref names, by ID or name. A
// password left out of the patch is kept; an empty one removes it. A new
// address or sign-in forgets the proxy's tests. The patch may be applied
// more than once.
type UpdateProxy struct {
	changes.Actor
	Ref   string
	Patch Patch
}

// Validate checks that there is a patch, and reads its fields before the
// transaction.
func (c UpdateProxy) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type updateProxy struct{ s *Service }

func (h updateProxy) Handle(ctx context.Context, in UpdateProxy) (upstream.Proxy, error) {
	p, err := h.s.proxy(ctx, in.Ref)
	if err != nil {
		return upstream.Proxy{}, err
	}
	present, err := in.Patch.Fields()
	if err != nil {
		return upstream.Proxy{}, err
	}
	id, created, check, failures, down, oldURL, oldUser := p.ID, p.CreatedAt, p.Check, p.Failures, p.DownSince, p.URL, p.Username
	if err := in.Patch.Apply(&p); err != nil {
		return upstream.Proxy{}, err
	}
	p.ID, p.CreatedAt, p.Check, p.Failures, p.DownSince = id, created, check, failures, down
	if p.URL != oldURL || p.Username != oldUser || present["password"] {
		// A test of what it was says nothing of what it is: its
		// providers take requests again until a test finds it down.
		p.ResetHealth()
	}
	if err := h.s.Repo.UpdateProxy(ctx, &p); err != nil {
		return upstream.Proxy{}, err
	}
	detail := map[string]any{"name": p.Name}
	for k := range present {
		detail["set_"+k] = true
	}
	changes.Raise(ctx, in.By, "update", "proxy", p.ID.String(), detail)
	return p, nil
}
