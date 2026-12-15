package weir

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/trans"
	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain/alert"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// newSyncer returns the catalog syncer. Its client retries transient
// failures, bounds each fetch and needs no guard: an admin chose the URLs.
func newSyncer(cfg config.Catalog, st catalog.Store, ins *telemetry.Instruments) *catalog.Syncer {
	var transport http.RoundTripper = http.DefaultTransport.(*http.Transport).Clone()
	if ins != nil {
		// Inside the retries, so that each try has a client span.
		transport = ins.HTTPTransport(transport)
	}
	client := &http.Client{Transport: trans.ChainClient(transport,
		trans.ClientRetry(resil.Retry{Attempts: 3, Delay: 2 * time.Second, Jitter: 0.2}),
		trans.ClientTimeout(cfg.Timeout))}
	return catalog.NewSyncer(catalog.Config{
		ModelsDevURL: cfg.ModelsDevURL, LiteLLMURL: cfg.LiteLLMURL, Interval: cfg.Interval,
		MaxBytes: cfg.MaxBytes, Client: client,
	}, st)
}

// syncCatalog syncs the catalogs, logs and alerts what changed, and makes
// every instance load the new copy.
func (a *app) syncCatalog(ctx context.Context, force bool) ([]catalog.Report, error) {
	reports, err := a.syncer.Sync(ctx, force)
	changed := false
	for _, r := range reports {
		switch {
		case r.Skipped:
			continue
		case r.Error != "":
			a.logger.WarnContext(ctx, "catalog sync failed; the last good copy stays", slog.String("source", r.Source), slog.String("error", r.Error))
			continue
		}
		a.logger.InfoContext(ctx, "catalog synced", slog.String("source", r.Source), slog.Int("models", r.Models),
			slog.Int("added", len(r.Added)), slog.Int("removed", len(r.Removed)), slog.Int("repriced", len(r.Repriced)))
		changed = changed || r.Changed()
	}
	if err != nil {
		a.logger.ErrorContext(ctx, "cannot store the catalog", slog.Any("error", err))
		return reports, err
	}
	if !changed {
		return reports, nil
	}
	if summary := catalog.Summary(reports); summary != "" {
		a.logger.InfoContext(ctx, "catalog changed", slog.String("changes", summary))
		if a.cfg.Catalog.Alert {
			data := map[string]any{}
			for _, r := range reports {
				if r.Changed() && !r.First {
					data[r.Source] = map[string]any{"added": r.Added, "removed": r.Removed, "repriced": r.Repriced}
				}
			}
			a.emit(ctx, alert.CatalogChangedEvent(summary, data))
		}
	}
	if err := a.store.Notify(ctx); err != nil {
		a.logger.WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	return reports, a.reload(ctx)
}

// loadCatalog reads the synced catalogs when they changed since the last
// load. A copy that cannot be read leaves the one in memory.
func (a *app) loadCatalog(ctx context.Context) {
	at, err := a.store.CatalogVersion(ctx)
	if err != nil {
		a.logger.WarnContext(ctx, "cannot read the catalog version", slog.Any("error", err))
		return
	}
	if at.Equal(a.catalogAt) {
		return
	}
	ok := true
	if src, err := a.store.CatalogSource(ctx, catalog.ModelsDev); err == nil {
		info, err := catalog.DecodeInfo(src.Data)
		if err == nil {
			a.catalog.Set(info)
		} else {
			ok = false
			a.logger.WarnContext(ctx, "cannot read the models.dev catalog", slog.Any("error", err))
		}
	}
	if src, err := a.store.CatalogSource(ctx, catalog.LiteLLM); err == nil {
		entries, err := catalog.DecodeEntries(src.Data)
		if err == nil {
			err = a.prices.SetSynced(entries)
		}
		if err != nil {
			ok = false
			a.logger.WarnContext(ctx, "cannot read the LiteLLM catalog", slog.Any("error", err))
		}
	}
	if ok {
		a.catalogAt = at
	}
}

// syncLoop syncs the catalogs that are due, several times an interval so
// that another instance's claim does not delay a sync by a whole interval.
func (a *app) syncLoop(ctx context.Context) error {
	tick := min(max(a.cfg.Catalog.Interval/4, time.Minute), time.Hour)
	run := func(ctx context.Context) {
		ctx, span := a.tracer.Start(ctx, "catalog.sync", trace.WithNewRoot())
		defer span.End()
		reports, err := a.syncCatalog(ctx, false)
		for _, r := range reports {
			if r.Error != "" && err == nil {
				err = errors.New(r.Source + ": " + r.Error)
			}
		}
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
	}
	run(ctx)
	a.every(ctx, tick, run)
	return nil
}
