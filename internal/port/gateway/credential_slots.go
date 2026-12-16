package gateway

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
)

// CredentialSlots tracks in-flight requests across gateway instances.
type CredentialSlots interface {
	// HoldCredential returns a nil release and no error if the credential is full.
	HoldCredential(context.Context, uuid.UUID, time.Time) (context.Context, func(), error)
	CredentialLoads(context.Context, []uuid.UUID) (map[uuid.UUID]inference.CredentialLoad, error)
}

func (g *Gateway) holdCredential(ctx context.Context, c inference.Candidate, waitUntil time.Time) (context.Context, func(), error) {
	if c.Cred == nil || c.Cred.MaxConcurrency == 0 {
		return ctx, func() {}, nil
	}
	if g.o.CredentialSlots == nil {
		return ctx, nil, errors.New("credential slots are unavailable")
	}
	return g.o.CredentialSlots.HoldCredential(ctx, c.Cred.ID, waitUntil)
}
