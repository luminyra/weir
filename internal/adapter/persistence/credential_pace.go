package persistence

import (
	"context"
	"database/sql"
	"time"
	"uuid"

	"github.com/luminyra/cask"
)

// PaceCredential reserves the next start of a call of a kind on a
// credential, every interval apart across instances, when it comes within
// maxWait. It returns how long to wait for it, and false, reserving
// nothing, when the next start is later than maxWait. The database's
// clock decides, so instances' clocks need not agree.
func (s *Store) PaceCredential(ctx context.Context, id uuid.UUID, kind string, interval, maxWait time.Duration) (time.Duration, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, slotLeaseIO)
	defer cancel()
	args := cask.Args{"credential": id, "kind": kind, "interval": interval.Microseconds()}
	var wait time.Duration
	var ok bool
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, `INSERT INTO credential_pace (credential_id, kind, next_at)
			VALUES (@credential, @kind, 'epoch') ON CONFLICT DO NOTHING`, args); err != nil {
			return err
		}
		// The row lock orders the reservations of a credential.
		row, err := s.db.Get[struct {
			Wait int64 `db:"wait"`
		}](ctx, `SELECT GREATEST(0, (EXTRACT(EPOCH FROM (next_at - clock_timestamp())) * 1000000)::BIGINT) AS wait
			FROM credential_pace WHERE credential_id=@credential AND kind=@kind FOR UPDATE`, args)
		if err != nil {
			return err
		}
		wait = time.Duration(row.Wait) * time.Microsecond
		if ok = wait <= maxWait; !ok {
			return nil
		}
		_, err = s.db.Exec(ctx, `UPDATE credential_pace
			SET next_at = GREATEST(next_at, clock_timestamp()) + @interval * interval '1 microsecond'
			WHERE credential_id=@credential AND kind=@kind`, args)
		return err
	})
	return wait, ok, err
}
