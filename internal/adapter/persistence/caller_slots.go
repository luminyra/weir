package persistence

import (
	"context"
	"database/sql"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/inference"
)

// HoldCaller claims capacity for a request at every configured scope in one
// transaction. It returns the name of the exhausted scope on denial.
func (s *Store) HoldCaller(parent context.Context, p *inference.Principal) (context.Context, func(), string, error) {
	ctx, cancel := context.WithTimeout(parent, slotLeaseIO)
	defer cancel()
	args := cask.Args{"application": p.Application.ID, "member": p.Member.ID, "key": p.Key.ID,
		"lease": uuid.NewV7(), "seconds": slotLeaseTTL.Seconds()}
	// Always lock in the same order so requests overlapping at several
	// scopes cannot deadlock one another.
	scopes := []struct {
		name, table, column string
		cap                 int
	}{
		{"application", "applications", "application_id", p.Application.MaxConcurrency},
		{"member", "members", "member_id", p.Member.MaxConcurrency},
		{"key", "keys", "key_id", p.Key.MaxConcurrency},
	}
	var full string
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context) error {
		full = ""
		for _, scope := range scopes {
			if scope.cap == 0 {
				continue
			}
			a := cask.Args{"owner": args[scope.name]}
			policy, err := s.db.Get[struct {
				Limit int `db:"max_concurrency"`
			}](ctx, "SELECT max_concurrency FROM "+scope.table+" WHERE id=@owner FOR UPDATE", a)
			if err != nil {
				return err
			}
			if policy.Limit == 0 {
				continue
			}
			usage, err := s.db.Get[struct {
				InFlight int64 `db:"in_flight"`
			}](ctx, "SELECT count(*) AS in_flight FROM caller_slots WHERE "+scope.column+
				"=@owner AND expires_at > clock_timestamp()", a)
			if err != nil {
				return err
			}
			if usage.InFlight >= int64(policy.Limit) {
				full = scope.name
				return nil
			}
		}
		_, err := s.db.Exec(ctx, `INSERT INTO caller_slots (id, application_id, member_id, key_id, expires_at)
			VALUES (@lease, @application, @member, @key, clock_timestamp() + @seconds * interval '1 second')`, args)
		return err
	})
	if err != nil || full != "" {
		return parent, nil, full, err
	}
	leaseCtx, release := s.keepSlot(parent, "caller_slots", args)
	return leaseCtx, release, "", nil
}

// SweepCallerSlots removes expired admissions left by stopped instances.
func (s *Store) SweepCallerSlots(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "DELETE FROM caller_slots WHERE expires_at <= clock_timestamp()", cask.Args{})
	return err
}
