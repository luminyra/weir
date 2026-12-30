package persistence

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/upstream"
)

type providerPO struct {
	ID             uuid.UUID                        `db:"id,pk"`
	Name           string                           `db:"name"`
	Preset         string                           `db:"preset"`
	Endpoints      cask.JSON[map[string]string]     `db:"endpoints"`
	Headers        cask.JSON[map[string]string]     `db:"headers"`
	Options        cask.JSON[map[string]string]     `db:"options"`
	Proxy          string                           `db:"proxy"`
	ProxyID        *uuid.UUID                       `db:"proxy_id"`
	Disabled       bool                             `db:"disabled"`
	DisabledReason string                           `db:"disabled_reason"`
	DisabledBy     string                           `db:"disabled_by"`
	NoProbe        bool                             `db:"no_probe"`
	Quota          *cask.JSON[upstream.QuotaSource] `db:"quota"`
	Rewrite        cask.JSON[[]rewrite.Rule]        `db:"rewrite"`
	WebSearch      *cask.JSON[upstream.WebSearch]   `db:"web_search"`
	Models         cask.JSON[[]string]              `db:"models"`
	CreatedAt      time.Time                        `db:"created_at"`
	UpdatedAt      time.Time                        `db:"updated_at"`
}

func (po providerPO) domain() upstream.Provider {
	return upstream.Provider{
		ID: po.ID, Name: po.Name, Preset: po.Preset, Endpoints: po.Endpoints.V,
		Headers: po.Headers.V, Options: po.Options.V, Proxy: po.Proxy, ProxyID: po.ProxyID, Disabled: po.Disabled, DisabledReason: po.DisabledReason,
		DisabledBy: po.DisabledBy, NoProbe: po.NoProbe, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
		Quota: jsonPtr(po.Quota), Rewrite: po.Rewrite.V, WebSearch: jsonPtr(po.WebSearch), Models: emptyNil(po.Models.V),
	}
}

func providerRow(p *upstream.Provider) providerPO {
	endpoints, headers, options := p.Endpoints, p.Headers, p.Options
	if endpoints == nil {
		endpoints = map[string]string{}
	}
	if headers == nil {
		headers = map[string]string{}
	}
	if options == nil {
		options = map[string]string{}
	}
	return providerPO{
		ID: p.ID, Name: p.Name, Preset: p.Preset, Endpoints: cask.JSON[map[string]string]{V: endpoints},
		Headers: cask.JSON[map[string]string]{V: headers},
		Options: cask.JSON[map[string]string]{V: options}, Proxy: p.Proxy, ProxyID: p.ProxyID, Disabled: p.Disabled, DisabledReason: p.DisabledReason,
		DisabledBy: p.DisabledBy, NoProbe: p.NoProbe, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		Quota: toJSONPtr(p.Quota), Rewrite: cask.JSON[[]rewrite.Rule]{V: rules(p.Rewrite)}, WebSearch: toJSONPtr(p.WebSearch),
		Models: cask.JSON[[]string]{V: models(p.Models)},
	}
}

// models stores no models as an empty list, as the column's default does.
func models(m []string) []string {
	if m == nil {
		return []string{}
	}
	return m
}

// emptyNil reads an empty list as none.
func emptyNil(m []string) []string {
	if len(m) == 0 {
		return nil
	}
	return m
}

// rules stores no rules as an empty list, as the column's default does.
func rules(r []rewrite.Rule) []rewrite.Rule {
	if r == nil {
		return []rewrite.Rule{}
	}
	return r
}

// jsonPtr and toJSONPtr convert an optional JSON column.
func jsonPtr[T any](j *cask.JSON[T]) *T {
	if j == nil {
		return nil
	}
	v := j.V
	return &v
}

func toJSONPtr[T any](v *T) *cask.JSON[T] {
	if v == nil {
		return nil
	}
	return &cask.JSON[T]{V: *v}
}

// withCredentials adds their credentials, decrypted, to providers. One that
// does not decrypt has a Problem and keeps none of the others from serving.
// With all, list is every provider, and it fails when no credential
// decrypts: then the keys are wrong, not a credential.
func (s *Store) withCredentials(ctx context.Context, list []upstream.Provider, all bool) ([]upstream.Provider, error) {
	if len(list) == 0 {
		return list, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	rows, err := s.db.List[credentialPO](ctx, "SELECT * FROM provider_credentials WHERE provider_id IN (@ids) ORDER BY created_at, id",
		cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	byProvider := map[uuid.UUID][]upstream.Credential{}
	var unopened []error
	for _, po := range rows {
		c, err := s.credentialDomain(po)
		if err != nil {
			unopened = append(unopened, err)
		}
		byProvider[c.ProviderID] = append(byProvider[c.ProviderID], c)
	}
	if all && len(unopened) > 0 && len(unopened) == len(rows) {
		return nil, fmt.Errorf("none of the %d provider credentials decrypts: %w", len(rows), unopened[0])
	}
	for i := range list {
		list[i].Credentials = byProvider[list[i].ID]
	}
	return list, nil
}

// Providers lists the providers by name, with decrypted credentials.
func (s *Store) Providers(ctx context.Context) ([]upstream.Provider, error) {
	rows, err := s.db.List[providerPO](ctx, "SELECT * FROM providers ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	list, err := s.withCredentials(ctx, mapRows(rows, providerPO.domain), true)
	if err != nil {
		return nil, err
	}
	return list, s.withProxies(ctx, list)
}

// withProxies fills in the address of each provider's pool proxy, and
// whether it is down.
func (s *Store) withProxies(ctx context.Context, list []upstream.Provider) error {
	var proxies map[uuid.UUID]upstream.Proxy
	for i := range list {
		if list[i].ProxyID == nil {
			continue
		}
		if proxies == nil {
			all, err := s.Proxies(ctx)
			if err != nil {
				return err
			}
			proxies = make(map[uuid.UUID]upstream.Proxy, len(all))
			for _, p := range all {
				proxies[p.ID] = p
			}
		}
		if p, ok := proxies[*list[i].ProxyID]; ok {
			list[i].ProxyAddress = p.Address()
			list[i].ProxyDown = p.DownSince != nil
		}
	}
	return nil
}

// Provider returns a provider by ID, with its decrypted credentials.
func (s *Store) Provider(ctx context.Context, id uuid.UUID) (upstream.Provider, error) {
	po, err := s.providers.Get(ctx, id)
	if err != nil {
		return upstream.Provider{}, mapErr(err)
	}
	list, err := s.withCredentials(ctx, []upstream.Provider{po.domain()}, false)
	if err != nil {
		return upstream.Provider{}, err
	}
	return list[0], s.withProxies(ctx, list)
}

// CreateProvider inserts p and its credentials, setting their IDs and
// times. p.Credential, when set, becomes a credential labelled "default".
// The caller validated p against the presets.
func (s *Store) CreateProvider(ctx context.Context, p *upstream.Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.Credential != "" && len(p.Credentials) > 0 {
		return domain.Invalid("credential", "give credential or credentials, not both")
	}
	p.ID = uuid.NewV7()
	p.CreatedAt = s.stamp()
	p.UpdatedAt = p.CreatedAt
	creds := p.Credentials
	if p.Credential != "" {
		creds = []upstream.Credential{{Label: upstream.DefaultCredential, Secret: p.Credential}}
	}
	for i := range creds {
		if err := creds[i].Validate(); err != nil {
			return err
		}
	}
	return s.db.Tx(ctx, func(ctx context.Context) error {
		po := providerRow(p)
		if err := s.providers.Insert(ctx, &po); err != nil {
			return mapErr(err)
		}
		for i := range creds {
			creds[i].ProviderID = p.ID
			if err := s.CreateCredential(ctx, &creds[i]); err != nil {
				return err
			}
		}
		p.Credential, p.Credentials = "", creds
		return nil
	})
}

// RenameTargets points the route targets that name the provider old, in
// any case, at new, keeping each route's targets in order.
func (s *Store) RenameTargets(ctx context.Context, old, new string) (int, error) {
	res, err := s.db.Exec(ctx, `UPDATE routes SET updated_at = now(), targets = (
		SELECT jsonb_agg(CASE WHEN lower(t->>'provider') = lower(@old) THEN jsonb_set(t, '{provider}', to_jsonb(@new::text)) ELSE t END ORDER BY n)
		FROM jsonb_array_elements(targets) WITH ORDINALITY AS x(t, n))
		WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(targets) t WHERE lower(t->>'provider') = lower(@old))`,
		cask.Args{"old": old, "new": new})
	if err != nil {
		return 0, mapErr(err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// UpdateProvider writes p's own fields; its credentials change with
// [Store.UpdateCredential] and the like.
func (s *Store) UpdateProvider(ctx context.Context, p *upstream.Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.UpdatedAt = s.stamp()
	po := providerRow(p)
	return s.Tx(ctx, func(ctx context.Context) error {
		if err := s.leaveAddress(ctx, p.ID); err != nil {
			return err
		}
		return mapErr(s.providers.Update(ctx, &po, &po.Name, &po.Preset, &po.Endpoints, &po.Headers,
			&po.Options, &po.Proxy, &po.ProxyID, &po.Disabled, &po.DisabledReason, &po.DisabledBy, &po.NoProbe, &po.Quota, &po.Rewrite, &po.WebSearch, &po.Models, &po.UpdatedAt))
	})
}

// DisableProvider turns a provider off with a reason, unless it is off.
// It reports whether it changed the provider.
func (s *Store) DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	n, err := s.providers.UpdateWhere(ctx, cask.Args{"id": id, "disabled": false},
		cask.Args{"disabled": true, "disabled_reason": cleanText(reason), "disabled_by": upstream.DisabledAuto, "updated_at": s.stamp()})
	return n > 0, err
}

// EnableProvider turns on a provider that weir turned off, after a probe
// succeeded; one an admin turned off stays off. It reports whether it
// changed the provider.
func (s *Store) EnableProvider(ctx context.Context, id uuid.UUID) (bool, error) {
	n, err := s.providers.UpdateWhere(ctx, cask.Args{"id": id, "disabled": true, "disabled_by": upstream.DisabledAuto},
		cask.Args{"disabled": false, "disabled_reason": "", "disabled_by": "", "updated_at": s.stamp()})
	return n > 0, err
}

// DeleteProvider deletes a provider and its credentials.
func (s *Store) DeleteProvider(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.providers.Delete(ctx, id))
}
