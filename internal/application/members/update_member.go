package members

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// UpdateMember changes the member Ref names, by ID or name, with Edit.
// Edit may not change the member's ID, creation time or ward user, and
// runs again when the transaction is retried. Admins cannot disable or
// demote themselves.
type UpdateMember struct {
	changes.Actor
	Ref  string
	Edit func(*access.Member) error
}

// Validate checks that there is an edit; the edited member is validated
// when it is written.
func (c UpdateMember) Validate() error {
	if c.Edit == nil {
		return domain.Invalid("edit", "is required")
	}
	return nil
}

type updateMember struct{ repo Repository }

func (h updateMember) Handle(ctx context.Context, c UpdateMember) (access.Member, error) {
	m, err := memberByRef(ctx, h.repo, c.Ref)
	if err != nil {
		return m, err
	}
	id, created, app, user := m.ID, m.CreatedAt, m.WardAppID, m.WardUserID
	if err := c.Edit(&m); err != nil {
		return m, err
	}
	m.ID, m.CreatedAt, m.WardAppID, m.WardUserID = id, created, app, user
	if m.ID == c.By.Member && (m.Disabled || m.Role != access.RoleAdmin) {
		return m, domain.Violation("you cannot disable or demote yourself")
	}
	if err := h.repo.UpdateMember(ctx, &m); err != nil {
		return m, err
	}
	changes.Raise(ctx, c.By, "update", "member", m.ID.String(), map[string]any{"name": m.Name, "role": m.Role, "disabled": m.Disabled, "max_concurrency": m.MaxConcurrency})
	return m, nil
}
