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

// slotLeaseRetry spaces refreshes after one fails.
const slotLeaseRetry = 2 * time.Second

// slotLeaseMargin ends a request whose lease cannot be refreshed this long
// before the lease could expire, leaving room for a last probe to time out.
const slotLeaseMargin = 2 * slotLeaseIO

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
	// The lease was written by a transaction bounded by slotLeaseIO, so it
	// expires no sooner than slotLeaseTTL after this instant.
	granted := time.Now().Add(-slotLeaseIO)
	ctx, stop := keepLease(parent, granted, func(ctx context.Context) (bool, error) {
		res, err := s.db.Exec(ctx, `UPDATE `+table+`
			SET expires_at=clock_timestamp() + @seconds * interval '1 second'
			WHERE id=@lease AND expires_at > clock_timestamp()`, args)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		return n == 1, err
	})
	return ctx, func() {
		stop()
		cleanup, done := context.WithTimeout(context.WithoutCancel(parent), slotLeaseIO)
		defer done()
		// Expiration recovers the slot if the database is unreachable.
		_, _ = s.db.Exec(cleanup, "DELETE FROM "+table+" WHERE id=@lease", args)
	}
}

// keepLease refreshes a lease granted no earlier than granted until stop is
// called. refresh reports whether the lease row was still live and extended.
// A refresh that fails is retried: the lease is only given up, ending the
// returned context with inference.ErrSlotLost, when the row is gone or
// taken, or when the last confirmed extension is about to run out.
func keepLease(parent context.Context, granted time.Time, refresh func(context.Context) (bool, error)) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		confirmed := granted
		wait := slotLeaseRefresh
		timer := time.NewTimer(wait)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			// The database extends the lease after this instant, so it
			// outlives start + slotLeaseTTL when the refresh succeeds.
			start := time.Now()
			probe, stop := context.WithTimeout(ctx, slotLeaseIO)
			alive, err := refresh(probe)
			stop()
			switch {
			case ctx.Err() != nil:
				return
			case err == nil && alive:
				confirmed, wait = start, slotLeaseRefresh
			case err == nil:
				// The lease expired or was swept: its capacity may be reused.
				cancel(inference.ErrSlotLost)
				return
			default:
				// A database blip is not a lost lease. Stop only before
				// others may count the slot as free.
				left := time.Until(confirmed.Add(slotLeaseTTL - slotLeaseMargin))
				if left <= 0 {
					cancel(inference.ErrSlotLost)
					return
				}
				wait = min(slotLeaseRetry, left)
			}
			timer.Reset(wait)
		}
	}()
	return ctx, func() {
		cancel(nil)
		<-done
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
