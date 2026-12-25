package persistence

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/resil"
	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/usage"
)

const (
	// pendingLease is how long a request under way stays its instance's
	// without word from it, pendingInterval how often the instance renews
	// it and looks for requests others left.
	pendingLease    = time.Minute
	pendingInterval = pendingLease / 4
	// openWait is how long a request waits for a slot of the ledger before
	// it is refused, openTimeout how long opening it may take in all.
	openWait    = 500 * time.Millisecond
	openTimeout = 2 * time.Second
	// closeTimeout bounds how long a client waits for its usage to be
	// stored.
	closeTimeout = 5 * time.Second
	// DefaultLedgerConcurrency is how many requests may write to the ledger
	// at once unless configured.
	DefaultLedgerConcurrency = 8
)

// errLedgerBusy refuses a request while the ledger is slow.
var errLedgerBusy = errors.New("too many requests wait for their usage to be stored")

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
	// slots are the requests that write now.
	slots chan struct{}

	mu   sync.Mutex
	open map[uuid.UUID]struct{}
	// used are the keys used since the last round, and when.
	used map[string]time.Time
}

// UsageLedgerConfig configures a [UsageLedger].
type UsageLedgerConfig struct {
	// Concurrency is how many requests write at once. Zero means
	// [DefaultLedgerConcurrency].
	Concurrency int
	Logger      *slog.Logger
}

// NewUsageLedger returns a ledger in st, which should have connections of
// its own: one for each request that writes at once and one for Run. Usage
// that is slow to store then keeps none from other work.
func NewUsageLedger(st *Store, cfg UsageLedgerConfig) *UsageLedger {
	return &UsageLedger{store: st, logger: cfg.Logger, slots: make(chan struct{}, cmp.Or(cfg.Concurrency, DefaultLedgerConcurrency)),
		open: map[uuid.UUID]struct{}{}, used: map[string]time.Time{}}
}

// take waits for a slot until ctx ends.
func (l *UsageLedger) take(ctx context.Context) error {
	select {
	case l.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return errLedgerBusy
	}
}

func (l *UsageLedger) free() { <-l.slots }

// Open stores that the request of u is under way. It fails soon when the
// ledger is slow, since nothing is lost yet.
func (l *UsageLedger) Open(ctx context.Context, u Usage) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
	defer cancel()
	waiting, stop := context.WithTimeout(ctx, openWait)
	defer stop()
	if err := l.take(waiting); err != nil {
		return err
	}
	defer l.free()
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	err := l.take(ctx)
	if err == nil {
		err = l.close(ctx, u)
		l.free()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.open, u.ID)
	if err == nil && u.KeyID != "" && u.CreatedAt.After(l.used[u.KeyID]) {
		l.used[u.KeyID] = u.CreatedAt
	}
	return err
}

func (l *UsageLedger) close(ctx context.Context, u Usage) error {
	return resil.Retry{Attempts: 20, Delay: 50 * time.Millisecond, MaxDelay: time.Second, Jitter: 0.2,
		Retryable: func(err error) bool { return !refusesData(err) },
	}.Do(ctx, func(ctx context.Context) error { return l.store.CloseUsage(ctx, u) })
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
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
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
			// Those of this instance may have expired in the database: leave
			// it to a round that can renew them to say whose are left behind.
			l.logger.WarnContext(ctx, "cannot renew the usage of requests under way", slog.Any("error", err))
			return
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

// TraceUsage totals the requests of a trace of an application, those under
// way included, and lists the first limit of them.
func (s *Store) TraceUsage(ctx context.Context, application uuid.UUID, traceID string, limit int) (reports.TraceUsage, error) {
	var out reports.TraceUsage
	args := cask.Args{"trace": traceID, "app": application, "limit": limit, "withheld": inference.Unstored}
	// One snapshot, so that a request that ends meanwhile counts once.
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		const of = " WHERE trace_id = @trace AND trace_id <> '' AND application_id = @app" // as their indexes ask
		// A request may be under way and logged when its usage could not be
		// stored in time.
		const underWay = of + " AND NOT EXISTS (SELECT 1 FROM usage_logs l WHERE l.trace_id = @trace AND l.id = usage_pending.id)"
		t, err := s.db.Get[struct {
			Logged    int         `db:"logged"`
			Pending   int         `db:"pending"`
			Cost      toll.Amount `db:"cost"`
			Withheld  toll.Amount `db:"withheld"`
			MayBeLow  bool        `db:"may_be_low"`
			Estimated bool        `db:"estimated"`
			Unknown   bool        `db:"unknown"`
		}](ctx, `SELECT count(*) AS logged, COALESCE(sum(cost), 0) AS cost,
			COALESCE(sum(cost) FILTER (WHERE error_kind = @withheld), 0) AS withheld,
			COALESCE(bool_or(cost_may_be_low), FALSE) AS may_be_low,
			COALESCE(bool_or(cost_status = 'estimated'), FALSE) AS estimated,
			COALESCE(bool_or(cost_status = 'unknown'), FALSE) AS unknown,
			(SELECT count(*) FROM usage_pending`+underWay+`) AS pending
			FROM usage_logs`+of, args)
		if err != nil {
			return err
		}
		logged, err := s.db.List[usagePO](ctx, "SELECT * FROM usage_logs"+of+" ORDER BY created_at, id LIMIT @limit", args)
		if err != nil {
			return err
		}
		// Their IDs are in the order of time.
		pending, err := s.db.List[pendingPO](ctx, "SELECT id, application_id, trace_id, record FROM usage_pending"+underWay+" ORDER BY id LIMIT @limit", args)
		if err != nil {
			return err
		}
		out = reports.TraceUsage{Requests: t.Logged + t.Pending, Cost: t.Cost, Withheld: t.Withheld, CostMayBeLow: t.MayBeLow}
		for status, any := range map[usage.CostStatus]bool{usage.CostExact: t.Logged > 0, usage.CostEstimated: t.Estimated,
			usage.CostUnknown: t.Unknown, usage.CostPending: t.Pending > 0} {
			if any {
				out.Status = out.Status.Worse(status)
			}
		}
		out.First = append(mapRows(logged, usagePO.domain), mapRows(pending, func(po pendingPO) Usage { return po.Record.V })...)
		slices.SortStableFunc(out.First, func(a, b Usage) int { return a.CreatedAt.Compare(b.CreatedAt) })
		out.First = out.First[:min(len(out.First), limit)]
		return nil
	})
	return out, err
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
