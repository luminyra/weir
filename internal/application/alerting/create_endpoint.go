package alerting

import (
	"context"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain/alert"
)

// CreateEndpoint adds an alert endpoint. A standard endpoint without a
// secret gets one, which the result carries to be shown once.
type CreateEndpoint struct {
	changes.Actor
	Endpoint alert.Endpoint
}

// Validate checks the endpoint.
func (c CreateEndpoint) Validate() error { return c.Endpoint.Validate() }

type createEndpoint struct{ s *Endpoints }

func (h createEndpoint) Handle(ctx context.Context, in CreateEndpoint) (Saved, error) {
	e := in.Endpoint
	secret, err := checkSecret(&e)
	if err != nil {
		return Saved{}, err
	}
	if err := h.s.Repo.CreateAlertEndpoint(ctx, &e); err != nil {
		return Saved{}, err
	}
	changes.Raise(ctx, in.By, "create", "alert", e.ID.String(), map[string]any{"name": e.Name, "format": e.Format})
	return Saved{Endpoint: e, Secret: secret}, nil
}
