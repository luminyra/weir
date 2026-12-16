package reports

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/usage"
)

// CredentialCapacity describes current shared occupancy. InFlight is absent for
// credentials without a concurrency limit, which do not acquire a shared slot.
type CredentialCapacity struct {
	ProviderID     uuid.UUID  `json:"provider_id" db:"provider_id"`
	Provider       string     `json:"provider" db:"provider"`
	CredentialID   *uuid.UUID `json:"credential_id,omitempty" db:"credential_id"`
	Credential     string     `json:"credential,omitempty" db:"credential"`
	MaxConcurrency int        `json:"max_concurrency" db:"max_concurrency"`
	InFlight       *int       `json:"in_flight,omitempty" db:"in_flight"`
	Disabled       bool       `json:"disabled" db:"disabled"`
}

// OperationsReader reads administrator-only capacity and routing reports.
type OperationsReader interface {
	Capacity(ctx context.Context) ([]CredentialCapacity, error)
	RecentRouting(ctx context.Context, route string, since time.Time) ([]usage.Record, error)
}
