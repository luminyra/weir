package members

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteProject deletes the project Ref names, by ID or name; its keys
// lose their project.
type DeleteProject struct {
	changes.Actor
	Ref string
}

type deleteProject struct{ repo Repository }

func (h deleteProject) Handle(ctx context.Context, c DeleteProject) (struct{}, error) {
	p, err := projectByRef(ctx, h.repo, c.Ref)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.repo.DeleteProject(ctx, p.ID); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, c.By, "delete", "project", p.ID.String(), map[string]any{"name": p.Name})
	return struct{}{}, nil
}
