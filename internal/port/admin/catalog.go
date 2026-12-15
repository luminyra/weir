package admin

import (
	"net/http"
	"strings"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"

	"github.com/luminyra/errs"
	"github.com/luminyra/toll"
	"github.com/luminyra/trans"
	"github.com/luminyra/weir/internal/adapter/catalog"
	"github.com/luminyra/weir/internal/port/gateway"
)

func (a *API) catalogStatus(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	sources, err := a.store.CatalogSources(r.Context())
	if err != nil {
		return fail(err)
	}
	if sources == nil {
		sources = []catalog.Source{}
	}
	models := 0
	if a.catalog != nil {
		models = a.catalog.Len()
	}
	return reply(w, http.StatusOK, map[string]any{"sources": sources, "models": models})
}

func (a *API) syncCatalog(w http.ResponseWriter, r *http.Request, p *gateway.Principal) error {
	if a.syncCatalogFn == nil {
		return errs.New("catalog sync is off", trans.Status(trans.FailedPrecondition), errs.Public.Attr("catalog sync is not configured"))
	}
	reports, err := a.syncCatalogFn(r.Context())
	if err != nil {
		return err
	}
	a.changed(r.Context(), p, "sync", "catalog", "", map[string]any{"sources": len(reports)})
	if reports == nil {
		reports = []catalog.Report{}
	}
	return reply(w, http.StatusOK, map[string]any{"sources": reports})
}

// catalogModel shows what weir knows of a model: the synced metadata, the
// admin's override and the price weir charges.
func (a *API) catalogModel(w http.ResponseWriter, r *http.Request, _ *gateway.Principal) error {
	name := r.PathValue("name")
	out := struct {
		Name            string         `json:"name"`
		Info            *catalog.Info  `json:"info,omitempty"`
		Override        *routing.Model `json:"override,omitempty"`
		Price           *toll.Price    `json:"price,omitempty"`
		ContextWindow   int            `json:"context_window,omitempty"`
		MaxOutputTokens int            `json:"max_output_tokens,omitempty"`
	}{Name: name}
	if a.catalog != nil {
		if info, ok := a.catalog.Lookup(name); ok {
			out.Info = &info
			out.ContextWindow, out.MaxOutputTokens = info.Context, info.Output
		}
	}
	models, err := a.store.Models(r.Context())
	if err != nil {
		return fail(err)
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
	if a.prices != nil {
		price, ok := a.prices.Lookup(name, "", a.now())
		if prefix, rest, cut := strings.Cut(name, "/"); !ok && cut {
			price, ok = a.prices.Lookup(rest, prefix, a.now())
		}
		if ok {
			out.Price = &price
		}
	}
	if out.Info == nil && out.Override == nil && out.Price == nil {
		return fail(domain.ErrNotFound)
	}
	return reply(w, http.StatusOK, out)
}
