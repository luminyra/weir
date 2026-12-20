package alerting

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
)

// UpdateEndpoint applies Patch to the alert endpoint Ref names, by ID or
// name: events the patch sets are replaced, and a new format drops a
// secret the patch does not set. A secret it generates is in the result,
// as CreateEndpoint's is. The patch may be applied more than once.
type UpdateEndpoint struct {
	changes.Actor
	Ref   string
	Patch Patch
}

// Validate checks that there is a patch, and reads its fields before the
// transaction.
func (c UpdateEndpoint) Validate() error {
	if c.Patch == nil {
		return domain.Invalid("patch", "is required")
	}
	_, err := c.Patch.Fields()
	return err
}

type updateEndpoint struct{ s *Endpoints }

func (h updateEndpoint) Handle(ctx context.Context, in UpdateEndpoint) (Saved, error) {
	e, err := h.s.endpoint(ctx, in.Ref)
	if err != nil {
		return Saved{}, err
	}
	present, err := in.Patch.Fields()
	if err != nil {
		return Saved{}, err
	}
	if present["events"] {
		e.Events = nil
	}
	id, created, format := e.ID, e.CreatedAt, e.Format
	if err := in.Patch.Apply(&e); err != nil {
		return Saved{}, err
	}
	e.ID, e.CreatedAt = id, created
	if e.Format != format && !present["secret"] {
		e.Secret = "" // a secret means something else in another format
	}
	if err := e.Validate(); err != nil {
		return Saved{}, err
	}
	secret, err := checkSecret(&e)
	if err != nil {
		return Saved{}, err
	}
	if err := h.s.Repo.UpdateAlertEndpoint(ctx, &e); err != nil {
		return Saved{}, err
	}
	detail := map[string]any{"name": e.Name}
	for k := range present {
		detail["set_"+k] = true
	}
	changes.Raise(ctx, in.By, "update", "alert", e.ID.String(), detail)
	return Saved{Endpoint: e, Secret: secret}, nil
}
