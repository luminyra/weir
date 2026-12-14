package persistence

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"
)

// LockExecutor reserves one PostgreSQL session for the loopback executor.
// Independent schemas use distinct locks. A lost session stops admissions.
func (s *Store) LockExecutor(ctx context.Context) (*Executor, error) {
	if s.db.Pool().Stats().MaxOpenConnections == 1 {
		return nil, errors.New("personal mode requires at least two database connections")
	}
	c, err := s.db.Pool().Conn(ctx)
	if err != nil {
		return nil, err
	}
	e := &Executor{conn: c}
	var ok bool
	err = c.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended(id::text, 0)) FROM workspace").Scan(&ok)
	if err != nil || !ok {
		e.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("another personal gateway is running on this workspace")
	}
	return e, nil
}

type Executor struct{ conn *sql.Conn }

func (e *Executor) Active(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return e.conn.PingContext(ctx) == nil
}

func (e *Executor) Close() {
	// Discard the session so its advisory lock never reenters the pool.
	_ = e.conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = e.conn.Close()
}
