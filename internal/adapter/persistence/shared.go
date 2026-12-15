package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/cask"
)

// HealthChannel is the PostgreSQL notification channel that carries a
// cooldown, as JSON, to every instance.
const HealthChannel = "weir_health"

// CounterTable is the table of the keys' shared request rate counters.
const CounterTable = "rate_counters"

// SetCooldown records a target's cooldown, unless one that ends later is in
// place, and tells every instance.
func (s *Store) SetCooldown(ctx context.Context, c upstream.Cooldown) error {
	payload, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
WITH up AS (
    INSERT INTO target_cooldowns (target, until, rate_limit) VALUES (@target, @until, @rate_limit)
    ON CONFLICT (target) DO UPDATE SET until = EXCLUDED.until, rate_limit = EXCLUDED.rate_limit
    WHERE target_cooldowns.until < EXCLUDED.until
    RETURNING 1
)
SELECT pg_notify('`+HealthChannel+`', @payload) FROM up`,
		cask.Args{"target": c.Target, "until": c.Until.UTC(), "rate_limit": c.RateLimit, "payload": string(payload)})
	return err
}

// ClearCooldown ends a target's cooldown early and tells every instance.
func (s *Store) ClearCooldown(ctx context.Context, target string) error {
	payload, err := json.Marshal(upstream.Cooldown{Target: target, Clear: true})
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
WITH gone AS (DELETE FROM target_cooldowns WHERE target = @target)
SELECT pg_notify('`+HealthChannel+`', @payload)`, cask.Args{"target": target, "payload": string(payload)})
	return err
}

// Cooldowns lists the cooldowns that have not ended.
func (s *Store) Cooldowns(ctx context.Context) ([]upstream.Cooldown, error) {
	type row struct {
		Target    string    `db:"target"`
		Until     time.Time `db:"until"`
		RateLimit bool      `db:"rate_limit"`
	}
	rows, err := s.db.List[row](ctx, "SELECT target, until, rate_limit FROM target_cooldowns WHERE until > @now", cask.Args{"now": s.stamp()})
	if err != nil {
		return nil, err
	}
	out := make([]upstream.Cooldown, len(rows))
	for i, r := range rows {
		out[i] = upstream.Cooldown{Target: r.Target, Until: r.Until, RateLimit: r.RateLimit}
	}
	return out, nil
}

// ParseCooldown reads the payload of a HealthChannel notification.
func ParseCooldown(payload string) (upstream.Cooldown, error) {
	var c upstream.Cooldown
	err := json.Unmarshal([]byte(payload), &c)
	return c, err
}

// SweepCooldowns deletes the cooldowns that have ended.
func (s *Store) SweepCooldowns(ctx context.Context) (int64, error) {
	res, err := s.db.Exec(ctx, "DELETE FROM target_cooldowns WHERE until <= @now", cask.Args{"now": s.stamp()})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ClaimLease takes or renews a lease for holder until ttl from now, by
// the database's clock, and reports whether holder has it: a lease
// another holder keeps is not taken until it expires.
func (s *Store) ClaimLease(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	type row struct {
		Name string `db:"name"`
	}
	_, err := s.db.Get[row](ctx, `
INSERT INTO leases (name, holder, until) VALUES (@name, @holder, now() + @ttl * interval '1 millisecond')
ON CONFLICT (name) DO UPDATE SET holder = EXCLUDED.holder, until = EXCLUDED.until
WHERE leases.holder = EXCLUDED.holder OR leases.until <= now()
RETURNING name`, cask.Args{"name": name, "holder": holder, "ttl": ttl.Milliseconds()})
	if errors.Is(err, cask.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ReleaseLease lets a lease go, if holder has it.
func (s *Store) ReleaseLease(ctx context.Context, name, holder string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM leases WHERE name = @name AND holder = @holder", cask.Args{"name": name, "holder": holder})
	return err
}

// SaveAffinity records that target served the session under key, warm
// until then, unless a later time is already recorded for the same
// target.
func (s *Store) SaveAffinity(ctx context.Context, key, target string, until time.Time) error {
	_, err := s.db.Exec(ctx, `
INSERT INTO session_affinity (key, target, until) VALUES (@key, @target, @until)
ON CONFLICT (key) DO UPDATE SET target = EXCLUDED.target, until = EXCLUDED.until
WHERE session_affinity.target <> EXCLUDED.target OR session_affinity.until < EXCLUDED.until`,
		cask.Args{"key": key, "target": target, "until": until.UTC()})
	return err
}

// Affinity returns the target that last served the session under key
// and until when, or ok false when none has or its time has passed.
func (s *Store) Affinity(ctx context.Context, key string) (target string, until time.Time, ok bool, err error) {
	type row struct {
		Target string    `db:"target"`
		Until  time.Time `db:"until"`
	}
	r, err := s.db.Get[row](ctx, "SELECT target, until FROM session_affinity WHERE key = @key AND until > @now", cask.Args{"key": key, "now": s.stamp()})
	if errors.Is(err, cask.ErrNotFound) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	return r.Target, r.Until, true, nil
}

// SweepAffinity deletes the sessions whose time has passed.
func (s *Store) SweepAffinity(ctx context.Context) (int64, error) {
	res, err := s.db.Exec(ctx, "DELETE FROM session_affinity WHERE until <= @now", cask.Args{"now": s.stamp()})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
