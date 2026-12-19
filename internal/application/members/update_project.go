package members

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// UpdateProject changes the project Ref names, by ID or name, with Edit.
// Edit may not change the project's ID or creation time, and runs again
// when the transaction is retried.
type UpdateProject struct {
	changes.Actor
	Ref  string
	Edit func(*access.Project) error
}

// Validate checks that there is an edit; the edited project is validated
// when it is written.
func (c UpdateProject) Validate() error {
	if c.Edit == nil {
		return domain.Invalid("edit", "is required")
	}
	return nil
}

type updateProject struct{ repo Repository }

func (h updateProject) Handle(ctx context.Context, c UpdateProject) (access.Project, error) {
	p, err := projectByRef(ctx, h.repo, c.Ref)
	if err != nil {
		return p, err
	}
	id, created := p.ID, p.CreatedAt
	if err := c.Edit(&p); err != nil {
		return p, err
	}
	p.ID, p.CreatedAt = id, created
	if err := h.repo.UpdateProject(ctx, &p); err != nil {
		return p, err
	}
	changes.Raise(ctx, c.By, "update", "project", p.ID.String(), map[string]any{"name": p.Name})
	return p, nil
}
