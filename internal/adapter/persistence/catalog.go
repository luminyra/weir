package persistence

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"time"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/adapter/catalog"
)

type catalogPO struct {
	Source    string     `db:"source"`
	URL       string     `db:"url"`
	Data      []byte     `db:"data"`
	Models    int        `db:"models"`
	SyncedAt  *time.Time `db:"synced_at"`
	CheckedAt time.Time  `db:"checked_at"`
	Error     string     `db:"error"`
}

func (po catalogPO) domain() catalog.Source {
	s := catalog.Source{Name: po.Source, URL: po.URL, Data: jsontext.Value(po.Data), Models: po.Models, CheckedAt: po.CheckedAt, Error: po.Error}
	if po.SyncedAt != nil {
		s.SyncedAt = *po.SyncedAt
	}
	return s
}

// ClaimCatalogSync marks a source checked and reports whether this
// instance should sync it: when no instance checked it within interval,
// or force is set.
func (s *Store) ClaimCatalogSync(ctx context.Context, source string, interval time.Duration, force bool) (bool, error) {
	now := s.stamp()
	before := now.Add(-interval)
	if force {
		before = now.Add(time.Hour)
	}
	type row struct {
		Source string `db:"source"`
	}
	_, err := s.db.Get[row](ctx, `
INSERT INTO catalog_sources (source, checked_at) VALUES (@source, @now)
ON CONFLICT (source) DO UPDATE SET checked_at = EXCLUDED.checked_at
WHERE catalog_sources.checked_at <= @before
RETURNING source`, cask.Args{"source": source, "now": now, "before": before})
	if errors.Is(err, cask.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// CatalogSource returns a source's stored copy; a source never synced has
// no data.
func (s *Store) CatalogSource(ctx context.Context, source string) (catalog.Source, error) {
	po, err := s.db.Get[catalogPO](ctx, "SELECT * FROM catalog_sources WHERE source = @source", cask.Args{"source": source})
	if errors.Is(err, cask.ErrNotFound) {
		return catalog.Source{Name: source}, nil
	}
	return po.domain(), err
}

// CatalogSources lists the sources without their data.
func (s *Store) CatalogSources(ctx context.Context) ([]catalog.Source, error) {
	rows, err := s.db.List[catalogPO](ctx, "SELECT source, url, NULL AS data, models, synced_at, checked_at, error FROM catalog_sources ORDER BY source")
	return mapRows(rows, catalogPO.domain), err
}

// CatalogVersion returns when a source was last synced, which changes
// whenever the data does.
func (s *Store) CatalogVersion(ctx context.Context) (time.Time, error) {
	type row struct {
		At *time.Time `db:"at"`
	}
	r, err := s.db.Get[row](ctx, "SELECT max(synced_at) AS at FROM catalog_sources")
	if err != nil || r.At == nil {
		return time.Time{}, err
	}
	return *r.At, nil
}

// SaveCatalogSource stores a successful sync.
func (s *Store) SaveCatalogSource(ctx context.Context, src catalog.Source) error {
	now := s.stamp()
	_, err := s.db.Exec(ctx, `
INSERT INTO catalog_sources (source, url, data, models, synced_at, checked_at, error)
VALUES (@source, @url, @data, @models, @now, @now, '')
ON CONFLICT (source) DO UPDATE SET url = EXCLUDED.url, data = EXCLUDED.data, models = EXCLUDED.models,
    synced_at = EXCLUDED.synced_at, checked_at = EXCLUDED.checked_at, error = ''`,
		cask.Args{"source": src.Name, "url": src.URL, "data": string(src.Data), "models": src.Models, "now": now})
	return err
}

// FailCatalogSync records why a sync failed and keeps the data.
func (s *Store) FailCatalogSync(ctx context.Context, source, reason string) error {
	_, err := s.db.Exec(ctx, `
INSERT INTO catalog_sources (source, checked_at, error) VALUES (@source, @now, @reason)
ON CONFLICT (source) DO UPDATE SET error = EXCLUDED.error`,
		cask.Args{"source": source, "now": s.stamp(), "reason": reason})
	return err
}
