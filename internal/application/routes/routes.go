// Package routes manages how weir routes requests: routes and their
// targets, the settings and prices of models, and the public model
// catalogs weir syncs.
package routes

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Service runs the route, model and catalog use cases.
type Service struct {
	Repo      Repository
	Endpoints Endpoints
	// Runtime is the serving gateway; it may be set after the gateway is
	// built, before the first request.
	Runtime Runtime
	// QueueDepth is the serving instance's number of waiting requests.
	QueueDepth func(uuid.UUID) int
	// Catalog, Prices and Syncer may be nil: then weir knows no catalog,
	// no prices beyond the models', or cannot sync.
	Catalog Catalog
	Prices  Prices
	Syncer  Syncer
	// Presets may be nil: then weir offers no built-in models.
	Presets Presets
	Alerts  Alerts
	Changes Changes
	// AlertCatalog alerts when a sync changes a catalog.
	AlertCatalog bool
	Logger       *slog.Logger
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s *Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}

// List lists routes by name.
func (s *Service) List(ctx context.Context, q page.Query) (page.Page[routing.Route], error) {
	return s.Repo.RoutesPage(ctx, q)
}

// Get returns a route by ID or name.
func (s *Service) Get(ctx context.Context, ref string) (routing.Route, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.Route(ctx, id)
	}
	list, err := s.Repo.Routes(ctx)
	if err != nil {
		return routing.Route{}, err
	}
	for _, rt := range list {
		if strings.EqualFold(rt.Name, ref) {
			return rt, nil
		}
	}
	return routing.Route{}, domain.ErrNotFound
}

// Status returns the route ref names and what this instance knows of
// each of its targets and credentials: whether it takes requests and how
// fast it was.
func (s *Service) Status(ctx context.Context, ref string) (routing.Route, []TargetStatus, error) {
	rt, err := s.Get(ctx, ref)
	if err != nil {
		return rt, nil, err
	}
	list, ok := s.Runtime.RouteStatus(rt.Name)
	if !ok {
		return rt, nil, domain.ErrNotFound
	}
	return rt, list, nil
}

// check validates a route, its targets and its nesting; was is the
// route's name before the change, empty for a new one.
func (s *Service) check(ctx context.Context, rt *routing.Route, was string) error {
	if err := rt.Validate(); err != nil {
		return err
	}
	if err := s.checkTargets(ctx, rt); err != nil {
		return err
	}
	return s.checkNesting(ctx, rt, was)
}

// checkTargets rejects targets that name no provider, and those of an
// embedding, rerank, transcription or speech route whose provider has no
// endpoint for it.
func (s *Service) checkTargets(ctx context.Context, rt *routing.Route) error {
	list, err := s.Repo.Providers(ctx)
	if err != nil {
		return err
	}
	for _, t := range rt.Targets {
		if t.Route != "" {
			continue // checkNesting looks at it
		}
		i := slices.IndexFunc(list, func(p upstream.Provider) bool { return strings.EqualFold(p.Name, t.Provider) })
		if i < 0 {
			return domain.Invalid("targets", "provider "+t.Provider+" does not exist")
		}
		need := ""
		switch rt.Kind {
		case routing.KindEmbedding, routing.KindTranscription, routing.KindSpeech:
			need = upstream.DialectOpenAI
		case routing.KindRerank:
			need = upstream.EndpointRerank
		}
		if need == "" {
			continue
		}
		eps, err := s.Endpoints.Endpoints(&list[i])
		if err != nil {
			return err
		}
		if _, ok := eps[need]; !ok {
			return domain.Invalid("targets", "provider "+t.Provider+" has no "+need+" endpoint for "+rt.Kind+" requests")
		}
	}
	return nil
}

// checkNesting rejects a route whose route targets do not exist, are of
// another kind, lead back to it or nest too deep, and a change to a route
// that breaks one of the routes that target it. was is the route's name
// before the change, empty for a new one.
func (s *Service) checkNesting(ctx context.Context, rt *routing.Route, was string) error {
	list, err := s.Repo.Routes(ctx)
	if err != nil {
		return err
	}
	all := make(map[string]*routing.Route, len(list)+1)
	for i := range list {
		if list[i].ID != rt.ID {
			all[strings.ToLower(list[i].Name)] = &list[i]
		}
	}
	all[strings.ToLower(rt.Name)] = rt
	if was != "" && !strings.EqualFold(was, rt.Name) {
		if by := targetedBy(list, was); by != "" {
			return domain.Invalid("name", "route "+by+" targets route "+was+"; change that target first")
		}
	}
	for _, other := range all {
		if err := routing.Nesting(other, all); err != nil {
			return err
		}
	}
	return nil
}

// targetedBy names a route among list with a target that is route name,
// empty when none has.
func targetedBy(list []routing.Route, name string) string {
	for _, rt := range list {
		if slices.ContainsFunc(rt.Targets, func(t routing.Target) bool { return strings.EqualFold(t.Route, name) }) {
			return rt.Name
		}
	}
	return ""
}

// Create adds a route.
func (s *Service) Create(ctx context.Context, actor access.Actor, rt routing.Route) (routing.Route, error) {
	if err := s.check(ctx, &rt, ""); err != nil {
		return rt, err
	}
	if err := s.Repo.CreateRoute(ctx, &rt); err != nil {
		return rt, err
	}
	s.Changes.Record(ctx, actor, "create", "route", rt.ID.String(), map[string]any{"name": rt.Name, "targets": len(rt.Targets), "strategy": rt.Strategy, "queue_limit": rt.QueueLimit, "queue_wait_ms": rt.QueueWaitMillis})
	return rt, nil
}

// Update changes the route ref names. Targets the patch sets are
// replaced, not merged; sticky alone sets the stickiness too.
func (s *Service) Update(ctx context.Context, actor access.Actor, ref string, patch Patch) (routing.Route, error) {
	rt, err := s.Get(ctx, ref)
	if err != nil {
		return rt, err
	}
	id, created, was := rt.ID, rt.CreatedAt, rt.Name
	present, err := patch.Fields()
	if err != nil {
		return rt, err
	}
	if present["targets"] {
		rt.Targets = nil
	}
	if present["rewrite"] {
		rt.Rewrite = nil
	}
	if present["sticky"] && !present["stickiness"] {
		rt.Stickiness = "" // taken from sticky
	}
	if err := patch.Apply(&rt); err != nil {
		return rt, err
	}
	rt.ID, rt.CreatedAt = id, created
	if err := s.check(ctx, &rt, was); err != nil {
		return rt, err
	}
	if err := s.Repo.UpdateRoute(ctx, &rt); err != nil {
		return rt, err
	}
	s.Changes.Record(ctx, actor, "update", "route", rt.ID.String(), map[string]any{"name": rt.Name, "targets": len(rt.Targets), "strategy": rt.Strategy, "queue_limit": rt.QueueLimit, "queue_wait_ms": rt.QueueWaitMillis})
	return rt, nil
}

// Delete deletes the route ref names, unless another route targets it.
func (s *Service) Delete(ctx context.Context, actor access.Actor, ref string) error {
	rt, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	list, err := s.Repo.Routes(ctx)
	if err != nil {
		return err
	}
	if by := targetedBy(list, rt.Name); by != "" {
		return domain.Invalid("route", "route "+by+" targets route "+rt.Name+"; change that target first")
	}
	if err := s.Repo.DeleteRoute(ctx, rt.ID); err != nil {
		return err
	}
	s.Changes.Record(ctx, actor, "delete", "route", rt.ID.String(), map[string]any{"name": rt.Name})
	return nil
}
