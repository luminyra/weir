package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
)

type routePO struct {
	ID              uuid.UUID                   `db:"id,pk"`
	Name            string                      `db:"name"`
	Description     string                      `db:"description"`
	Kind            string                      `db:"kind"`
	Strategy        string                      `db:"strategy"`
	QueueLimit      int                         `db:"queue_limit"`
	QueueWaitMillis int                         `db:"queue_wait_ms"`
	Sticky          bool                        `db:"sticky"`
	Stickiness      string                      `db:"stickiness"`
	Targets         cask.JSON[[]routing.Target] `db:"targets"`
	Rewrite         cask.JSON[[]rewrite.Rule]   `db:"rewrite"`
	WebSearch       string                      `db:"web_search"`
	SafetyPolicy    *uuid.UUID                  `db:"safety_policy"`
	CreatedAt       time.Time                   `db:"created_at"`
	UpdatedAt       time.Time                   `db:"updated_at"`
}

func (po routePO) domain() routing.Route {
	return routing.Route{ID: po.ID, Name: po.Name, Description: po.Description, Kind: po.Kind, Strategy: routing.Strategy(po.Strategy), QueueLimit: po.QueueLimit, QueueWaitMillis: po.QueueWaitMillis,
		Sticky: po.Sticky, Stickiness: routing.Stickiness(po.Stickiness), Targets: po.Targets.V, Rewrite: po.Rewrite.V, WebSearch: po.WebSearch, SafetyPolicy: po.SafetyPolicy, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

func routeRow(r *routing.Route) routePO {
	return routePO{ID: r.ID, Name: r.Name, Description: r.Description, Kind: r.Kind, Strategy: string(r.Strategy), QueueLimit: r.QueueLimit, QueueWaitMillis: r.QueueWaitMillis, Sticky: r.Sticky,
		Stickiness: string(r.Stickiness), Targets: cask.JSON[[]routing.Target]{V: r.Targets}, Rewrite: cask.JSON[[]rewrite.Rule]{V: rules(r.Rewrite)}, WebSearch: r.WebSearch, SafetyPolicy: r.SafetyPolicy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// Routes lists the routes by name.
func (s *Store) Routes(ctx context.Context) ([]routing.Route, error) {
	rows, err := s.db.List[routePO](ctx, "SELECT * FROM routes ORDER BY lower(name)")
	return mapRows(rows, routePO.domain), err
}

// Route returns a route by ID.
func (s *Store) Route(ctx context.Context, id uuid.UUID) (routing.Route, error) {
	po, err := s.routes.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// CreateRoute inserts r, setting its ID and times.
func (s *Store) CreateRoute(ctx context.Context, r *routing.Route) error {
	if err := r.Validate(); err != nil {
		return err
	}
	r.ID = uuid.NewV7()
	r.CreatedAt = s.stamp()
	r.UpdatedAt = r.CreatedAt
	po := routeRow(r)
	return policyErr(s.routes.Insert(ctx, &po))
}

// UpdateRoute writes r, replacing its targets.
func (s *Store) UpdateRoute(ctx context.Context, r *routing.Route) error {
	if err := r.Validate(); err != nil {
		return err
	}
	r.UpdatedAt = s.stamp()
	po := routeRow(r)
	return policyErr(s.routes.Update(ctx, &po, &po.Name, &po.Description, &po.Kind, &po.Strategy, &po.QueueLimit, &po.QueueWaitMillis, &po.Sticky, &po.Stickiness, &po.Targets, &po.Rewrite, &po.WebSearch, &po.SafetyPolicy, &po.UpdatedAt))
}

// DeleteRoute deletes a route.
func (s *Store) DeleteRoute(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.routes.Delete(ctx, id))
}

type modelPO struct {
	Name          string                 `db:"name,pk"`
	Price         *cask.JSON[toll.Price] `db:"price"`
	ContextWindow int                    `db:"context_window"`
	MaxOutput     int                    `db:"max_output_tokens"`
	UpdatedAt     time.Time              `db:"updated_at"`
}

func (po modelPO) domain() routing.Model {
	m := routing.Model{Name: po.Name, ContextWindow: po.ContextWindow, MaxOutputTokens: po.MaxOutput, UpdatedAt: po.UpdatedAt}
	if po.Price != nil {
		price := po.Price.V
		m.Price = &price
	}
	return m
}

// Models lists the models by name.
func (s *Store) Models(ctx context.Context) ([]routing.Model, error) {
	rows, err := s.db.List[modelPO](ctx, "SELECT * FROM models ORDER BY name")
	return mapRows(rows, modelPO.domain), err
}

// PutModel inserts or replaces m.
func (s *Store) PutModel(ctx context.Context, m *routing.Model) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.UpdatedAt = s.stamp()
	po := modelPO{Name: m.Name, ContextWindow: m.ContextWindow, MaxOutput: m.MaxOutputTokens, UpdatedAt: m.UpdatedAt}
	if m.Price != nil {
		po.Price = &cask.JSON[toll.Price]{V: *m.Price}
	}
	return mapErr(s.models.Upsert(ctx, &po))
}

// Model returns a model's settings by name.
func (s *Store) Model(ctx context.Context, name string) (routing.Model, error) {
	po, err := s.models.Get(ctx, name)
	return po.domain(), mapErr(err)
}

// DeleteModel deletes a model.
func (s *Store) DeleteModel(ctx context.Context, name string) error {
	return mapErr(s.models.Delete(ctx, name))
}
