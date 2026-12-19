package members

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/access"
)

// CreateMember adds a member that weir keeps alone, without a ward user.
type CreateMember struct {
	changes.Actor
	Member access.Member
}

// Validate checks the member to create.
func (c CreateMember) Validate() error {
	m := c.Member
	m.WardAppID, m.WardUserID = "", ""
	return m.Validate()
}

type createMember struct{ repo Repository }

func (h createMember) Handle(ctx context.Context, c CreateMember) (access.Member, error) {
	m := c.Member
	m.WardAppID, m.WardUserID = "", ""
	if err := h.repo.CreateMember(ctx, &m); err != nil {
		return m, err
	}
	changes.Raise(ctx, c.By, "create", "member", m.ID.String(), map[string]any{"name": m.Name, "role": m.Role, "max_concurrency": m.MaxConcurrency})
	return m, nil
}
