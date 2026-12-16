package gateway

import (
	"context"
	"log/slog"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
)

func (x *exchange) credentialLoads(ctx context.Context, until time.Time) map[uuid.UUID]inference.CredentialLoad {
	slots := x.g.o.CredentialSlots
	if slots == nil {
		return nil
	}
	use := x.strategy == routing.StrategyLeastLoaded
	for _, c := range x.cands {
		use = use || c.UsesLeastLoaded()
	}
	if !use {
		return nil
	}
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, c := range x.cands {
		if c.Cred != nil && c.Cred.MaxConcurrency > 0 && !seen[c.Cred.ID] {
			ids = append(ids, c.Cred.ID)
			seen[c.Cred.ID] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	deadline := time.Now().Add(250 * time.Millisecond)
	if !until.IsZero() && until.Before(deadline) {
		deadline = until
	}
	read, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	loads, err := slots.CredentialLoads(read, ids)
	if err != nil {
		x.g.o.Logger.DebugContext(ctx, "cannot sample credential load", slog.Any("error", err))
		return nil
	}
	return loads
}
