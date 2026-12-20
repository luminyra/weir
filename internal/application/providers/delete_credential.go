package providers

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteCredential deletes the credential Credential, by ID or label, of
// the provider Ref names.
type DeleteCredential struct {
	changes.Actor
	Ref, Credential string
}

type deleteCredential struct{ s *Service }

func (h deleteCredential) Handle(ctx context.Context, in DeleteCredential) (struct{}, error) {
	p, c, err := h.s.credential(ctx, in.Ref, in.Credential)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Repo.DeleteCredential(ctx, c.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label})
	return struct{}{}, nil
}
