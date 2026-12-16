package persistence

import (
	"context"
	"time"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain/usage"
)

func (s *Store) Capacity(ctx context.Context) ([]reports.CredentialCapacity, error) {
	return s.db.List[reports.CredentialCapacity](ctx, `SELECT p.id AS provider_id, p.name AS provider,
		c.id AS credential_id, COALESCE(c.label, '') AS credential, COALESCE(c.max_concurrency, 0) AS max_concurrency,
		p.disabled OR COALESCE(c.disabled, false) AS disabled,
		CASE WHEN c.max_concurrency > 0 THEN
			(SELECT count(*) FROM credential_slots l WHERE l.credential_id = c.id AND l.expires_at > now())
		END AS in_flight
	FROM providers p LEFT JOIN provider_credentials c ON c.provider_id = p.id
	ORDER BY lower(p.name), lower(c.label)`)
}

func (s *Store) RecentRouting(ctx context.Context, route string, since time.Time) ([]usage.Record, error) {
	rows, err := s.db.List[usagePO](ctx, `SELECT * FROM (
		SELECT * FROM usage_logs WHERE created_at >= @since
		ORDER BY created_at DESC, id DESC LIMIT 500
	) recent
	WHERE (@route = '' OR route = @route)
	  AND (routing_events <> '[]'::jsonb OR status >= 400 OR attempts > 1)
	ORDER BY created_at DESC, id DESC LIMIT 30`, cask.Args{"since": since, "route": route})
	out := make([]usage.Record, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.domain())
	}
	return out, err
}
