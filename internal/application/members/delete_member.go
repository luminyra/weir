package members

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
)

// DeleteMember deletes the member Ref names, by ID or name, with their
// keys. Members cannot delete themselves.
type DeleteMember struct {
	changes.Actor
	Ref string
}

type deleteMember struct{ repo Repository }

func (h deleteMember) Handle(ctx context.Context, c DeleteMember) (struct{}, error) {
	m, err := memberByRef(ctx, h.repo, c.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if m.ID == c.By.Member {
		return struct{}{}, domain.Violation("you cannot delete yourself")
	}
	if err := h.repo.DeleteMember(ctx, m.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, c.By, "delete", "member", m.ID.String(), map[string]any{"name": m.Name})
	return struct{}{}, nil
}
