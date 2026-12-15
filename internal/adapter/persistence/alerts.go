package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"

	"github.com/luminyra/cask"
)

type alertEndpointPO struct {
	ID        uuid.UUID           `db:"id,pk"`
	Name      string              `db:"name"`
	URL       string              `db:"url"`
	Format    string              `db:"format"`
	Secret    string              `db:"secret"`
	Events    cask.JSON[[]string] `db:"events"`
	Disabled  bool                `db:"disabled"`
	CreatedAt time.Time           `db:"created_at"`
	UpdatedAt time.Time           `db:"updated_at"`
}

func (s *Store) alertDomain(po alertEndpointPO) (alert.Endpoint, error) {
	owner := po.ID.String()
	u, err := s.keys.OpenString(po.URL, owner)
	if err != nil {
		return alert.Endpoint{}, err
	}
	secret, err := s.keys.OpenString(po.Secret, owner)
	if err != nil {
		return alert.Endpoint{}, err
	}
	return alert.Endpoint{
		ID: po.ID, Name: po.Name, URL: u, Format: alert.Format(po.Format), Secret: secret, Events: po.Events.V,
		Disabled: po.Disabled, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}, nil
}

func (s *Store) alertRow(e *alert.Endpoint) alertEndpointPO {
	owner := e.ID.String()
	events := e.Events
	if events == nil {
		events = []string{}
	}
	return alertEndpointPO{
		ID: e.ID, Name: e.Name, URL: s.keys.SealString(e.URL, owner), Format: string(e.Format), Secret: s.keys.SealString(e.Secret, owner),
		Events: cask.JSON[[]string]{V: events}, Disabled: e.Disabled, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// AlertEndpoints lists every alert endpoint by name, with its URL and
// secret.
func (s *Store) AlertEndpoints(ctx context.Context) ([]alert.Endpoint, error) {
	rows, err := s.db.List[alertEndpointPO](ctx, "SELECT * FROM alert_endpoints ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	out := make([]alert.Endpoint, 0, len(rows))
	for _, po := range rows {
		e, err := s.alertDomain(po)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// AlertEndpointsPage lists alert endpoints by name.
func (s *Store) AlertEndpointsPage(ctx context.Context, q page.Query) (page.Page[alert.Endpoint], error) {
	return findPage(ctx, s.alerts, nil, "name", q, s.alertDomain)
}

// AlertEndpoint returns an alert endpoint by ID.
func (s *Store) AlertEndpoint(ctx context.Context, id uuid.UUID) (alert.Endpoint, error) {
	po, err := s.alerts.Get(ctx, id)
	if err != nil {
		return alert.Endpoint{}, mapErr(err)
	}
	return s.alertDomain(po)
}

// AlertEndpointByName returns an alert endpoint by name, ignoring case.
func (s *Store) AlertEndpointByName(ctx context.Context, name string) (alert.Endpoint, error) {
	po, err := s.db.Get[alertEndpointPO](ctx, "SELECT * FROM alert_endpoints WHERE lower(name) = lower(@name)", cask.Args{"name": name})
	if err != nil {
		return alert.Endpoint{}, mapErr(err)
	}
	return s.alertDomain(po)
}

// CreateAlertEndpoint inserts e, setting its ID and times.
func (s *Store) CreateAlertEndpoint(ctx context.Context, e *alert.Endpoint) error {
	if err := e.Validate(); err != nil {
		return err
	}
	e.ID = uuid.NewV7()
	e.CreatedAt = s.stamp()
	e.UpdatedAt = e.CreatedAt
	po := s.alertRow(e)
	return mapErr(s.alerts.Insert(ctx, &po))
}

// UpdateAlertEndpoint writes e.
func (s *Store) UpdateAlertEndpoint(ctx context.Context, e *alert.Endpoint) error {
	if err := e.Validate(); err != nil {
		return err
	}
	e.UpdatedAt = s.stamp()
	po := s.alertRow(e)
	return mapErr(s.alerts.Update(ctx, &po, &po.Name, &po.URL, &po.Format, &po.Secret, &po.Events, &po.Disabled, &po.UpdatedAt))
}

// DeleteAlertEndpoint deletes an alert endpoint.
func (s *Store) DeleteAlertEndpoint(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.alerts.Delete(ctx, id))
}

// ClaimAlert records that the alert with the key is sent, and reports
// false when it already was.
func (s *Store) ClaimAlert(ctx context.Context, key string) (bool, error) {
	res, err := s.db.Exec(ctx, "INSERT INTO alert_claims (claim_key) VALUES (@key) ON CONFLICT DO NOTHING", cask.Args{"key": key})
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SweepAlertClaims forgets the claims older than before.
func (s *Store) SweepAlertClaims(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.Exec(ctx, "DELETE FROM alert_claims WHERE created_at < @before", cask.Args{"before": before.UTC()})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// KeysExpiring lists the keys, not revoked, that expire after now and no
// later than before.
func (s *Store) KeysExpiring(ctx context.Context, now, before time.Time) ([]access.Key, error) {
	rows, err := s.db.List[keyPO](ctx, `SELECT * FROM keys WHERE revoked_at IS NULL AND expires_at > @now AND expires_at <= @before ORDER BY expires_at`,
		cask.Args{"now": now.UTC(), "before": before.UTC()})
	return mapRows(rows, keyPO.domain), err
}
