package persistence

import (
	"context"
	"encoding/json"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// QuotaChannel is the PostgreSQL notification channel that carries a
// credential's quota, as JSON, to every instance.
const QuotaChannel = "weir_quota"

type quotaPO struct {
	CredentialID uuid.UUID                         `db:"credential_id"`
	ProviderID   uuid.UUID                         `db:"provider_id"`
	Windows      cask.JSON[[]upstream.QuotaWindow] `db:"windows"`
	Balance      *float64                          `db:"balance"`
	Currency     string                            `db:"currency"`
	Available    *bool                             `db:"available"`
	Estimated    bool                              `db:"estimated"`
	LowBalance   *float64                          `db:"low_balance"`
	Plan         string                            `db:"plan"`
	ReadAt       *time.Time                        `db:"read_at"`
	Error        string                            `db:"error"`
	ErrorAt      *time.Time                        `db:"error_at"`
}

// SaveQuota records a credential's quota and tells every instance. A
// quota of a provider deleted meanwhile is dropped.
func (s *Store) SaveQuota(ctx context.Context, q upstream.Quota) error {
	q.Error, q.Plan, q.Currency = cleanText(q.Error), cleanText(q.Plan), cleanText(q.Currency)
	payload, err := json.Marshal(q)
	if err != nil {
		return err
	}
	windows := q.Windows
	if windows == nil {
		windows = []upstream.QuotaWindow{}
	}
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		v := t.UTC()
		return &v
	}
	_, err = s.db.Exec(ctx, `
WITH up AS (
    INSERT INTO provider_quotas (credential_id, provider_id, windows, balance, currency, available, estimated, low_balance, plan, read_at, error, error_at)
    SELECT @credential_id, @provider_id, @windows, @balance, @currency, @available, @estimated, @low_balance, @plan, @read_at, @error, @error_at
    WHERE EXISTS (SELECT 1 FROM providers WHERE id = @provider_id)
    ON CONFLICT (credential_id) DO UPDATE SET provider_id = EXCLUDED.provider_id, windows = EXCLUDED.windows,
        balance = EXCLUDED.balance, currency = EXCLUDED.currency, available = EXCLUDED.available,
        estimated = EXCLUDED.estimated, low_balance = EXCLUDED.low_balance, plan = EXCLUDED.plan,
        read_at = EXCLUDED.read_at, error = EXCLUDED.error, error_at = EXCLUDED.error_at
    RETURNING 1
)
SELECT pg_notify('`+QuotaChannel+`', @payload) FROM up`,
		cask.Args{"credential_id": q.CredentialID, "provider_id": q.ProviderID, "windows": cask.JSON[[]upstream.QuotaWindow]{V: windows},
			"balance": q.Balance, "currency": q.Currency, "available": q.Available,
			"estimated": q.Estimated, "low_balance": q.LowBalance, "plan": q.Plan, "read_at": utc(q.ReadAt),
			"error": q.Error, "error_at": utc(q.ErrorAt), "payload": string(payload)})
	return err
}

// Quotas lists the quotas read.
func (s *Store) Quotas(ctx context.Context) ([]upstream.Quota, error) {
	rows, err := s.db.List[quotaPO](ctx, "SELECT * FROM provider_quotas ORDER BY provider_id, credential_id")
	if err != nil {
		return nil, err
	}
	out := make([]upstream.Quota, len(rows))
	for i, r := range rows {
		out[i] = upstream.Quota{ProviderID: r.ProviderID, CredentialID: r.CredentialID, Windows: r.Windows.V, Balance: r.Balance,
			Currency: r.Currency, Available: r.Available, Estimated: r.Estimated, LowBalance: r.LowBalance, Plan: r.Plan, ReadAt: r.ReadAt, Error: r.Error, ErrorAt: r.ErrorAt}
	}
	return out, nil
}

// ParseQuota reads the payload of a QuotaChannel notification.
func ParseQuota(payload string) (upstream.Quota, error) {
	var q upstream.Quota
	err := json.Unmarshal([]byte(payload), &q)
	return q, err
}

// SweepQuotas deletes the quotas of credentials that no longer exist.
func (s *Store) SweepQuotas(ctx context.Context) (int64, error) {
	res, err := s.db.Exec(ctx, `
DELETE FROM provider_quotas q WHERE NOT EXISTS (SELECT 1 FROM provider_credentials c WHERE c.id = q.credential_id)
AND q.credential_id <> q.provider_id`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
