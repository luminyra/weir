package persistence

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

type credentialPO struct {
	ID             uuid.UUID                     `db:"id,pk"`
	ProviderID     uuid.UUID                     `db:"provider_id"`
	Label          string                        `db:"label"`
	Secret         string                        `db:"secret"`
	Weight         int                           `db:"weight"`
	MaxConcurrency int                           `db:"max_concurrency"`
	MinInterval    int                           `db:"min_interval_ms"`
	SearchInterval int                           `db:"search_min_interval_ms"`
	PriceRate      string                        `db:"price_rate"`
	SpendCap       *cask.JSON[upstream.SpendCap] `db:"spend_cap"`
	Balance        *cask.JSON[upstream.Balance]  `db:"balance"`
	Disabled       bool                          `db:"disabled"`
	DisabledReason string                        `db:"disabled_reason"`
	DisabledBy     string                        `db:"disabled_by"`
	CreatedAt      time.Time                     `db:"created_at"`
	UpdatedAt      time.Time                     `db:"updated_at"`
}

// credentialDomain opens a credential's secret. One that does not open comes
// with the error, and without its secret but with a Problem, for the lists
// that keep it.
func (s *Store) credentialDomain(po credentialPO) (upstream.Credential, error) {
	problem := ""
	secret, err := s.keys.OpenString(po.Secret, po.ID.String())
	if err != nil {
		problem = "the stored secret does not decrypt; check secrets.key or enter the secret again"
		err = errors.Join(errors.New("credential "+po.Label+" of provider "+po.ProviderID.String()+" does not decrypt; check secrets.key"), err)
	}
	return upstream.Credential{
		ID: po.ID, ProviderID: po.ProviderID, Label: po.Label, Secret: secret, Weight: po.Weight, MaxConcurrency: po.MaxConcurrency,
		MinIntervalMillis: po.MinInterval, SearchMinIntervalMillis: po.SearchInterval,
		PriceRate: po.PriceRate, SpendCap: jsonPtr(po.SpendCap), Balance: jsonPtr(po.Balance),
		Disabled: po.Disabled, DisabledReason: po.DisabledReason, DisabledBy: po.DisabledBy,
		Problem: problem, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}, err
}

func (s *Store) credentialRow(c *upstream.Credential) credentialPO {
	return credentialPO{
		ID: c.ID, ProviderID: c.ProviderID, Label: c.Label, Secret: s.keys.SealString(c.Secret, c.ID.String()), Weight: c.Weight, MaxConcurrency: c.MaxConcurrency,
		MinInterval: c.MinIntervalMillis, SearchInterval: c.SearchMinIntervalMillis,
		PriceRate: c.PriceRate, SpendCap: toJSONPtr(c.SpendCap), Balance: toJSONPtr(c.Balance),
		Disabled: c.Disabled, DisabledReason: c.DisabledReason, DisabledBy: c.DisabledBy,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

// Credentials lists a provider's credentials, oldest first, those that do
// not decrypt with their Problem.
func (s *Store) Credentials(ctx context.Context, provider uuid.UUID) ([]upstream.Credential, error) {
	rows, err := s.db.List[credentialPO](ctx, "SELECT * FROM provider_credentials WHERE provider_id = @id ORDER BY created_at, id",
		cask.Args{"id": provider})
	if err != nil {
		return nil, err
	}
	out := make([]upstream.Credential, 0, len(rows))
	for _, po := range rows {
		c, _ := s.credentialDomain(po) // its Problem says so
		out = append(out, c)
	}
	return out, nil
}

// Credential returns a credential by ID.
func (s *Store) Credential(ctx context.Context, id uuid.UUID) (upstream.Credential, error) {
	po, err := s.credentials.Get(ctx, id)
	if err != nil {
		return upstream.Credential{}, mapErr(err)
	}
	return s.credentialDomain(po)
}

// CreateCredential inserts c into its provider's pool, setting its ID and
// times.
func (s *Store) CreateCredential(ctx context.Context, c *upstream.Credential) error {
	c.Problem = ""
	if err := c.Validate(); err != nil {
		return err
	}
	c.ID = uuid.NewV7()
	c.CreatedAt = s.stamp()
	c.UpdatedAt = c.CreatedAt
	po := s.credentialRow(c)
	err := s.credentials.Insert(ctx, &po)
	if err != nil && isForeignKey(err) {
		return domain.ErrNotFound
	}
	return mapErr(err)
}

// UpdateCredential writes c. It writes the secret only when it changed, as
// credential_addresses knows a secret by its sealed form. A credential with a
// Problem has none, and keeps the stored one that weir cannot open.
func (s *Store) UpdateCredential(ctx context.Context, c *upstream.Credential) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c.UpdatedAt = s.stamp()
	po := s.credentialRow(c)
	return s.Tx(ctx, func(ctx context.Context) error {
		if err := s.credentials.Update(ctx, &po, &po.Label, &po.Weight, &po.MaxConcurrency, &po.MinInterval, &po.SearchInterval, &po.PriceRate, &po.SpendCap, &po.Balance, &po.Disabled,
			&po.DisabledReason, &po.DisabledBy, &po.UpdatedAt); err != nil {
			return mapErr(err)
		}
		if _, linked := upstream.ParseOAuthGrant(c.Secret); linked || c.Problem != "" {
			return nil
		}
		stored, err := s.credentials.Get(ctx, c.ID)
		if err != nil {
			return mapErr(err)
		}
		if old, err := s.credentialDomain(stored); err == nil && old.Secret == c.Secret {
			return nil
		}
		return mapErr(s.credentials.Update(ctx, &po, &po.Secret))
	})
}

// DeleteCredential deletes a credential.
func (s *Store) DeleteCredential(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.credentials.Delete(ctx, id))
}

// DisableCredential turns a credential off with a reason, after the
// upstream refused it, unless it is off. It reports whether it changed
// the credential.
func (s *Store) DisableCredential(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	n, err := s.credentials.UpdateWhere(ctx, cask.Args{"id": id, "disabled": false},
		cask.Args{"disabled": true, "disabled_reason": cleanText(reason), "disabled_by": upstream.DisabledAuto, "updated_at": s.stamp()})
	return n > 0, err
}

// EnableCredential turns on a credential that weir turned off, after a
// probe succeeded; one an admin turned off stays off. It reports whether
// it changed the credential.
func (s *Store) EnableCredential(ctx context.Context, id uuid.UUID) (bool, error) {
	n, err := s.credentials.UpdateWhere(ctx, cask.Args{"id": id, "disabled": true, "disabled_by": upstream.DisabledAuto},
		cask.Args{"disabled": false, "disabled_reason": "", "disabled_by": "", "updated_at": s.stamp()})
	return n > 0, err
}

// ResealCredentials seals again the secrets sealed with an old key and
// reports how many it changed. It leaves a provider credential that does not
// open as it is, unless none opens: then the keys are wrong.
func (s *Store) ResealCredentials(ctx context.Context) (int, error) {
	rows, err := s.db.List[credentialPO](ctx, "SELECT * FROM provider_credentials")
	if err != nil {
		return 0, err
	}
	n := 0
	var unopened []error
	for _, po := range rows {
		if !s.keys.StaleString(po.Secret) {
			continue
		}
		c, err := s.credentialDomain(po)
		if err != nil {
			unopened = append(unopened, err)
			continue
		}
		sealed := s.keys.SealString(c.Secret, po.ID.String())
		var changed int64
		err = s.Tx(ctx, func(ctx context.Context) error {
			var err error
			changed, err = s.credentials.UpdateWhere(ctx, cask.Args{"id": po.ID, "secret": po.Secret}, cask.Args{"secret": sealed})
			if err != nil || changed == 0 {
				return err
			}
			return s.carryAddresses(ctx, po.ID, po.Secret, sealed)
		})
		if err != nil {
			return n, err
		}
		n += int(changed)
	}
	if len(unopened) > 0 && len(unopened) == len(rows) {
		return n, unopened[0]
	}
	for _, err := range unopened {
		slog.WarnContext(ctx, "credential not sealed with the current key", slog.Any("error", err))
	}
	for _, reseal := range []func(context.Context) (int, error){s.resealProxies, s.resealMCPServers, s.resealReleases} {
		m, err := reseal(ctx)
		n += m
		if err != nil {
			return n, err
		}
	}
	alerts, err := s.db.List[alertEndpointPO](ctx, "SELECT * FROM alert_endpoints")
	if err != nil {
		return n, err
	}
	for _, po := range alerts {
		if !s.keys.StaleString(po.URL) && !s.keys.StaleString(po.Secret) {
			continue
		}
		e, err := s.alertDomain(po)
		if err != nil {
			return n, err
		}
		row := s.alertRow(&e)
		if err := s.alerts.Update(ctx, &row, &row.URL, &row.Secret); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
