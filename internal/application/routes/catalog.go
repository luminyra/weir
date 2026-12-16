package routes

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/routing"
)

// ErrSyncOff reports that catalog sync is not configured.
var ErrSyncOff = errors.New("catalog sync is off")

// CatalogStatus lists the synced catalog sources and counts the models
// the loaded catalog knows.
func (s *Service) CatalogStatus(ctx context.Context) ([]CatalogSource, int, error) {
	sources, err := s.Repo.CatalogSources(ctx)
	if err != nil {
		return nil, 0, err
	}
	if sources == nil {
		sources = []CatalogSource{}
	}
	models := 0
	if s.Catalog != nil {
		models = s.Catalog.Len()
	}
	return sources, models, nil
}

// Sync syncs the catalogs that are due, or all of them when force is
// set, logs and alerts what changed, and makes every instance load the
// new copy.
func (s *Service) Sync(ctx context.Context, force bool) ([]SyncReport, error) {
	if s.Syncer == nil {
		return nil, ErrSyncOff
	}
	reports, err := s.Syncer.Sync(ctx, force)
	changed := false
	for _, r := range reports {
		switch {
		case r.Skipped:
			continue
		case r.Error != "":
			s.logger().WarnContext(ctx, "catalog sync failed; the last good copy stays", slog.String("source", r.Source), slog.String("error", r.Error))
			continue
		}
		s.logger().InfoContext(ctx, "catalog synced", slog.String("source", r.Source), slog.Int("models", r.Models),
			slog.Int("added", len(r.Added)), slog.Int("removed", len(r.Removed)), slog.Int("repriced", len(r.Repriced)))
		changed = changed || r.Changed()
	}
	if err != nil {
		s.logger().ErrorContext(ctx, "cannot store the catalog", slog.Any("error", err))
		return reports, err
	}
	if !changed {
		return reports, nil
	}
	if summary := Summary(reports); summary != "" {
		s.logger().InfoContext(ctx, "catalog changed", slog.String("changes", summary))
		if s.AlertCatalog && s.Alerts != nil {
			data := map[string]any{}
			for _, r := range reports {
				if r.Changed() && !r.First {
					data[r.Source] = map[string]any{"added": r.Added, "removed": r.Removed, "repriced": r.Repriced}
				}
			}
			s.Alerts.Emit(ctx, alert.CatalogChangedEvent(summary, data))
		}
	}
	return reports, s.Changes.Spread(ctx)
}

// SyncNow syncs every catalog at an actor's request and audits it.
func (s *Service) SyncNow(ctx context.Context, actor access.Actor) ([]SyncReport, error) {
	reports, err := s.Sync(ctx, true)
	if err != nil {
		return nil, err
	}
	s.Changes.Record(ctx, actor, "sync", "catalog", "", map[string]any{"sources": len(reports)})
	if reports == nil {
		reports = []SyncReport{}
	}
	return reports, nil
}

// ModelView is what weir knows of a model: the synced metadata, the
// admin's override and the price weir charges.
type ModelView struct {
	Name            string         `json:"name"`
	Info            *ModelInfo     `json:"info,omitempty"`
	Override        *routing.Model `json:"override,omitempty"`
	Price           *toll.Price    `json:"price,omitempty"`
	ContextWindow   int            `json:"context_window,omitempty"`
	MaxOutputTokens int            `json:"max_output_tokens,omitempty"`
}

// CatalogModel returns what weir knows of a model.
func (s *Service) CatalogModel(ctx context.Context, name string) (ModelView, error) {
	out := ModelView{Name: name}
	if s.Catalog != nil {
		if info, ok := s.Catalog.Lookup(name); ok {
			out.Info = &info
			out.ContextWindow, out.MaxOutputTokens = info.Context, info.Output
		}
	}
	models, err := s.Repo.Models(ctx)
	if err != nil {
		return out, err
	}
	for _, m := range models {
		if strings.EqualFold(m.Name, name) {
			out.Override = &m
			if m.ContextWindow > 0 {
				out.ContextWindow = m.ContextWindow
			}
			if m.MaxOutputTokens > 0 {
				out.MaxOutputTokens = m.MaxOutputTokens
			}
		}
	}
	if s.Prices != nil {
		price, ok := s.Prices.Lookup(name, "", s.now())
		if prefix, rest, cut := strings.Cut(name, "/"); !ok && cut {
			price, ok = s.Prices.Lookup(rest, prefix, s.now())
		}
		if ok {
			out.Price = &price
		}
	}
	if out.Info == nil && out.Override == nil && out.Price == nil {
		return out, domain.ErrNotFound
	}
	return out, nil
}
