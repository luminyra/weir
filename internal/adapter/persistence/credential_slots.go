package persistence

import (
	"context"
	"database/sql"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/inference"
)

const slotLeaseTTL = 60 * time.Second
const slotLeaseRefresh = 15 * time.Second
const slotLeaseIO = 3 * time.Second

// HoldCredential acquires a shared slot. A nil release with no error means
// the credential is full. The returned context ends if its lease is lost.
func (s *Store) HoldCredential(parent context.Context, id uuid.UUID, waitUntil time.Time) (context.Context, func(), error) {
	deadline := time.Now().Add(slotLeaseIO)
	if !waitUntil.IsZero() && waitUntil.Before(deadline) {
		deadline = waitUntil
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	lease := uuid.NewV7()
	args := cask.Args{"credential": id, "lease": lease, "seconds": slotLeaseTTL.Seconds()}
	var admitted, unlimited bool
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context) error {
		admitted, unlimited = false, false
		// Serialize admissions for the same credential. Request execution
		// happens outside the transaction, so this never locks an active stream.
		row, err := s.db.Get[struct {
			MaxConcurrency int `db:"max_concurrency"`
		}](ctx, "SELECT max_concurrency FROM provider_credentials WHERE id=@credential FOR UPDATE", args)
		if err != nil {
			return err
		}
		if row.MaxConcurrency == 0 {
			unlimited = true
			return nil
		}
		args["limit"] = row.MaxConcurrency
		res, err := s.db.Exec(ctx, `INSERT INTO credential_slots (id, credential_id, expires_at)
			SELECT @lease, @credential, clock_timestamp() + @seconds * interval '1 second'
			WHERE (SELECT count(*) FROM credential_slots WHERE credential_id=@credential AND expires_at > clock_timestamp()) < @limit`, args)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		admitted = n == 1
		return err
	})
	switch {
	case err != nil:
		return parent, nil, err
	case unlimited:
		return parent, func() {}, nil
	case !admitted:
		return parent, nil, nil
	}
	leaseCtx, release := s.keepSlot(parent, "credential_slots", args)
	return leaseCtx, release, nil
}

func (s *Store) keepSlot(parent context.Context, table string, args cask.Args) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(slotLeaseRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				probe, stop := context.WithTimeout(ctx, slotLeaseIO)
				res, err := s.db.Exec(probe, `UPDATE `+table+`
					SET expires_at=clock_timestamp() + @seconds * interval '1 second'
					WHERE id=@lease AND expires_at > clock_timestamp()`, args)
				stop()
				if err == nil {
					if n, err := res.RowsAffected(); err == nil && n == 1 {
						continue
					}
				}
				cancel(inference.ErrSlotLost)
				return
			}
		}
	}()
	return ctx, func() {
		cancel(nil)
		<-done
		cleanup, stop := context.WithTimeout(context.WithoutCancel(parent), slotLeaseIO)
		defer stop()
		// Expiration recovers the slot if the database is unreachable.
		_, _ = s.db.Exec(cleanup, "DELETE FROM "+table+" WHERE id=@lease", args)
	}
}

// SweepCredentialSlots removes expired leases left by stopped instances.
func (s *Store) SweepCredentialSlots(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "DELETE FROM credential_slots WHERE expires_at <= clock_timestamp()", cask.Args{})
	return err
}

// CredentialLoads returns one PostgreSQL snapshot of the requested capacities.
func (s *Store) CredentialLoads(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]inference.CredentialLoad, error) {
	rows, err := s.db.List[struct {
		ID uuid.UUID `db:"id"`
		inference.CredentialLoad
	}](ctx, `SELECT c.id, c.max_concurrency AS capacity,
		(SELECT count(*) FROM credential_slots l WHERE l.credential_id=c.id AND l.expires_at > now()) AS in_flight
		FROM provider_credentials c WHERE c.id IN (@ids) AND c.max_concurrency > 0`, cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]inference.CredentialLoad, len(rows))
	for _, row := range rows {
		out[row.ID] = row.CredentialLoad
	}
	return out, nil
}
