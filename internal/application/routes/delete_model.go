package routes

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
)

// DeleteModel deletes the settings of the model Name.
type DeleteModel struct {
	changes.Actor
	Name string
}

type deleteModel struct{ s *Service }

func (h deleteModel) Handle(ctx context.Context, in DeleteModel) (struct{}, error) {
	if err := h.s.Repo.DeleteModel(ctx, in.Name); err != nil {
		return struct{}{}, err
	}
	changes.Raise(ctx, in.By, "delete", "model", in.Name, nil)
	return struct{}{}, nil
}
