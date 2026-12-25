package members

import (
	"context"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// Profile is what members may change of their own.
type Profile struct {
	Name   *string `json:"name,omitempty"`
	Email  *string `json:"email,omitempty"`
	Avatar *string `json:"avatar,omitempty"`
}

// UpdateProfile changes the acting member's own profile with Edit, which
// runs again when the transaction is retried. It needs no admin: anyone
// signed in as a member may edit themselves, and only themselves.
type UpdateProfile struct {
	changes.Actor
	Edit func(*Profile) error
}

// Validate checks that there is an actor and an edit.
func (c UpdateProfile) Validate() error {
	if c.By.Member == (uuid.UUID{}) {
		return domain.Violation("sign in as a member to edit your profile")
	}
	if c.Edit == nil {
		return domain.Invalid("edit", "is required")
	}
	return nil
}

type updateProfile struct{ repo Repository }

func (h updateProfile) Handle(ctx context.Context, c UpdateProfile) (access.Member, error) {
	m, err := h.repo.LockMember(ctx, c.By.Member)
	if err != nil {
		return m, err
	}
	var p Profile
	if err := c.Edit(&p); err != nil {
		return m, err
	}
	if m.Linked() && (p.Name != nil && *p.Name != m.Name || p.Email != nil && *p.Email != m.Email) {
		return m, domain.Violation("ward keeps your name and email: change them there")
	}
	detail := map[string]any{}
	if p.Name != nil {
		m.Name, detail["name"] = *p.Name, *p.Name
	}
	if p.Email != nil {
		m.Email, detail["email"] = *p.Email, *p.Email
	}
	if p.Avatar != nil {
		m.Avatar, detail["avatar"] = *p.Avatar, *p.Avatar != ""
	}
	if err := h.repo.UpdateProfile(ctx, &m); err != nil {
		return m, err
	}
	changes.Raise(ctx, c.By, "update_profile", "member", m.ID.String(), detail)
	return m, nil
}
