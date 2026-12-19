package members

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/access"
)

// CreateProject adds a project.
type CreateProject struct {
	changes.Actor
	Project access.Project
}

// Validate checks the project to create.
func (c CreateProject) Validate() error { return c.Project.Validate() }

type createProject struct{ repo Repository }

func (h createProject) Handle(ctx context.Context, c CreateProject) (access.Project, error) {
	p := c.Project
	if err := h.repo.CreateProject(ctx, &p); err != nil {
		return p, err
	}
	changes.Raise(ctx, c.By, "create", "project", p.ID.String(), map[string]any{"name": p.Name})
	return p, nil
}
