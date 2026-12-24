package persistence

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/resil"

	"github.com/luminyra/weir/internal/domain/usage"
)

const (
	// pendingLease is how long a request under way stays its instance's
	// without word from it, pendingInterval how often the instance renews
	// it and looks for requests others left.
	pendingLease    = time.Minute
	pendingInterval = pendingLease / 4
	// ledgerTimeout bounds how long a client waits for its usage to be
	// stored.
	ledgerTimeout = 5 * time.Second
)

// interrupted is the error kind of a request whose instance was gone
// before it ended.
const interrupted = "interrupted"

type pendingPO struct {
	ID            uuid.UUID               `db:"id,pk"`
	ApplicationID uuid.UUID               `db:"application_id"`
	TraceID       string                  `db:"trace_id"`
	Record        cask.JSON[usage.Record] `db:"record"`
}

// UsageLedger stores the usage of applications that charge for it: that a
// request is under way before its provider is called, and what it used
// before the client gets the end of the answer. Run keeps the requests of
// this instance and settles those an instance left behind.
type UsageLedger struct {
	store  *Store
	logger *slog.Logger

	mu   sync.Mutex
	open map[uuid.UUID]struct{}
	// used are the keys used since the last round, and when.
	used map[string]time.Time
}

// NewUsageLedger returns a ledger in st.
func NewUsageLedger(st *Store, logger *slog.Logger) *UsageLedger {
	return &UsageLedger{store: st, logger: logger, open: map[uuid.UUID]struct{}{}, used: map[string]time.Time{}}
}

// Open stores that the request of u is under way.
func (l *UsageLedger) Open(ctx context.Context, u Usage) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ledgerTimeout)
	defer cancel()
	u = cleanUsage(u)
	record, err := json.Marshal(u)
	if err != nil {
		return err
	}
	if _, err := l.store.db.Exec(ctx, `INSERT INTO usage_pending (id, application_id, trace_id, record, expires_at)
		VALUES (@id, @app, @trace, @record::jsonb, now() + make_interval(secs => @lease))`,
		cask.Args{"id": u.ID, "app": *u.ApplicationID, "trace": u.TraceID, "record": string(record), "lease": pendingLease.Seconds()}); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open[u.ID] = struct{}{}
	return nil
}

// Close stores the usage of a request that Open stored, trying for a few
// seconds. A request that fails to close expires.
func (l *UsageLedger) Close(ctx context.Context, u Usage) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ledgerTimeout)
	defer cancel()
	err := resil.Retry{Attempts: 20, Delay: 50 * time.Millisecond, MaxDelay: time.Second, Jitter: 0.2,
		Retryable: func(err error) bool { return !refusesData(err) },
	}.Do(ctx, func(ctx context.Context) error { return l.store.CloseUsage(ctx, u) })
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.open, u.ID)
	if err == nil && u.KeyID != "" && u.CreatedAt.After(l.used[u.KeyID]) {
		l.used[u.KeyID] = u.CreatedAt
	}
	return err
}

// Run renews the requests under way and settles those left behind, until
// ctx ends.
func (l *UsageLedger) Run(ctx context.Context) error {
	ticker := time.NewTicker(pendingInterval)
	defer ticker.Stop()
	for {
		l.round(ctx)
		select {
		case <-ticker.C:
		case <-ctx.Done():
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ledgerTimeout)
			defer cancel()
			l.touch(ctx)
			return nil
		}
	}
}

func (l *UsageLedger) round(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, pendingInterval)
	defer cancel()
	l.mu.Lock()
	open := slices.Collect(maps.Keys(l.open))
	l.mu.Unlock()
	if len(open) > 0 {
		if _, err := l.store.db.Exec(ctx, "UPDATE usage_pending SET expires_at = now() + make_interval(secs => @lease) WHERE id IN (@ids)",
			cask.Args{"ids": open, "lease": pendingLease.Seconds()}); err != nil {
			l.logger.WarnContext(ctx, "cannot renew the usage of requests under way", slog.Any("error", err))
		}
	}
	left, err := l.store.ExpireUsage(ctx)
	if err != nil {
		l.logger.WarnContext(ctx, "cannot settle the usage of interrupted requests", slog.Any("error", err))
	}
	for _, u := range left {
		l.logger.WarnContext(ctx, "a request was interrupted and its cost is unknown", slog.String("id", u.ID.String()),
			slog.String("request_id", u.RequestID), slog.String("trace_id", u.TraceID))
	}
	l.touch(ctx)
}

// touch records when keys were used, apart from the requests: those of one
// key would otherwise wait for each other.
func (l *UsageLedger) touch(ctx context.Context) {
	l.mu.Lock()
	used := l.used
	l.used = map[string]time.Time{}
	l.mu.Unlock()
	for id, at := range used {
		if err := l.store.TouchKeys(ctx, []string{id}, at); err != nil {
			l.logger.WarnContext(ctx, "cannot record when keys were used", slog.Any("error", err))
			return
		}
	}
}

// PendingUsage lists the requests of a trace of an application that have
// not ended.
func (s *Store) PendingUsage(ctx context.Context, application uuid.UUID, traceID string) ([]Usage, error) {
	rows, err := s.db.List[pendingPO](ctx, `SELECT id, application_id, trace_id, record FROM usage_pending
		WHERE trace_id = @trace AND application_id = @app`, cask.Args{"trace": traceID, "app": application})
	return mapRows(rows, func(po pendingPO) Usage { return po.Record.V }), err
}

// CloseUsage stores the usage of a request in place of what is stored of
// it: that it is under way, or that it was interrupted.
func (s *Store) CloseUsage(ctx context.Context, u Usage) error {
	row := usageRow(u)
	return s.Tx(ctx, func(ctx context.Context) error {
		res, err := s.db.Exec(ctx, "DELETE FROM usage_pending WHERE id = @id", cask.Args{"id": row.ID})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			if _, err := s.db.Exec(ctx, "DELETE FROM usage_logs WHERE created_at = @at AND id = @id",
				cask.Args{"at": row.CreatedAt, "id": row.ID}); err != nil {
				return err
			}
		}
		return s.usage.InsertAll(ctx, []usagePO{row})
	})
}

// ExpireUsage moves the requests that expired to the usage log with an
// unknown cost, and returns them. One already logged stays as it is.
func (s *Store) ExpireUsage(ctx context.Context) ([]Usage, error) {
	var left []Usage
	err := s.Tx(ctx, func(ctx context.Context) error {
		left = nil // a retried transaction starts over
		rows, err := s.db.List[pendingPO](ctx, `DELETE FROM usage_pending WHERE id IN (
			SELECT id FROM usage_pending WHERE expires_at < now() LIMIT 500 FOR UPDATE SKIP LOCKED)
			RETURNING id, application_id, trace_id, record`)
		if err != nil {
			return err
		}
		for _, po := range rows {
			u := po.Record.V
			u.CostStatus, u.ErrorKind = usage.CostUnknown, interrupted
			row := usageRow(u)
			logged, err := s.usage.Exists(ctx, cask.Args{"id": row.ID, "created_at": row.CreatedAt})
			if err != nil {
				return err
			}
			if logged {
				continue
			}
			if err := s.usage.InsertAll(ctx, []usagePO{row}); err != nil {
				return err
			}
			left = append(left, u)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return left, nil
}
