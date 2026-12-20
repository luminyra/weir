package routes

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// world fakes every port of the service in memory.
type world struct {
	routes    map[uuid.UUID]routing.Route
	providers []upstream.Provider
	models    map[string]routing.Model
	sources   []CatalogSource
	reports   []SyncReport
	syncErr   error
	info      map[string]ModelInfo
	prices    map[string]toll.Price
	changes   []string
	events    []alert.Event
	spread    int
	fail      error
}

func newWorld() *world {
	return &world{routes: map[uuid.UUID]routing.Route{}, models: map[string]routing.Model{}, info: map[string]ModelInfo{}, prices: map[string]toll.Price{},
		providers: []upstream.Provider{{Name: "chat"}, {Name: "rr", Endpoints: map[string]string{upstream.EndpointRerank: "https://r"}}}}
}

func (w *world) Route(_ context.Context, id uuid.UUID) (routing.Route, error) {
	if r, ok := w.routes[id]; ok {
		return r, nil
	}
	return routing.Route{}, domain.ErrNotFound
}

func (w *world) Routes(context.Context) ([]routing.Route, error) {
	var out []routing.Route
	for _, r := range w.routes {
		out = append(out, r)
	}
	return out, w.fail
}

func (w *world) RoutesPage(ctx context.Context, _ page.Query) (page.Page[routing.Route], error) {
	list, err := w.Routes(ctx)
	return page.Page[routing.Route]{Items: list}, err
}

func (w *world) CreateRoute(_ context.Context, r *routing.Route) error {
	r.ID = uuid.NewV7()
	w.routes[r.ID] = *r
	return nil
}

func (w *world) UpdateRoute(_ context.Context, r *routing.Route) error {
	w.routes[r.ID] = *r
	return nil
}

func (w *world) DeleteRoute(_ context.Context, id uuid.UUID) error {
	delete(w.routes, id)
	return nil
}

func (w *world) Providers(context.Context) ([]upstream.Provider, error) { return w.providers, nil }

func (w *world) Model(_ context.Context, name string) (routing.Model, error) {
	if m, ok := w.models[name]; ok {
		return m, nil
	}
	return routing.Model{}, domain.ErrNotFound
}

func (w *world) Models(context.Context) ([]routing.Model, error) {
	var out []routing.Model
	for _, m := range w.models {
		out = append(out, m)
	}
	return out, w.fail
}

func (w *world) ModelsPage(ctx context.Context, _ page.Query) (page.Page[routing.Model], error) {
	list, err := w.Models(ctx)
	return page.Page[routing.Model]{Items: list}, err
}

func (w *world) PutModel(_ context.Context, m *routing.Model) error {
	if err := m.Validate(); err != nil {
		return err
	}
	w.models[m.Name] = *m
	return nil
}

func (w *world) DeleteModel(_ context.Context, name string) error {
	if _, ok := w.models[name]; !ok {
		return domain.ErrNotFound
	}
	delete(w.models, name)
	return nil
}

func (w *world) CatalogSources(context.Context) ([]CatalogSource, error) { return w.sources, w.fail }

func (w *world) Endpoints(p *upstream.Provider) (map[string]string, error) {
	if len(p.Endpoints) > 0 {
		return p.Endpoints, nil
	}
	return map[string]string{upstream.DialectOpenAI: "https://o"}, nil
}

func (w *world) RouteStatus(name string) ([]TargetStatus, bool) {
	for _, r := range w.routes {
		if r.Name == name && len(r.Targets) > 0 {
			return []TargetStatus{{Provider: "chat", Available: true}}, true
		}
	}
	return nil, false
}

func (w *world) Unpriced(time.Time) []UnpricedTarget { return nil }

func (w *world) Lookup(model string) (ModelInfo, bool) {
	i, ok := w.info[model]
	return i, ok
}

func (w *world) Len() int { return len(w.info) }

func (w *world) Sync(context.Context, bool) ([]SyncReport, error) { return w.reports, w.syncErr }

func (w *world) Emit(_ context.Context, e alert.Event) { w.events = append(w.events, e) }

func (w *world) Record(_ context.Context, _ access.Actor, action, resource, _ string, _ map[string]any) {
	w.changes = append(w.changes, action+" "+resource)
}

func (w *world) Spread(context.Context) error {
	w.spread++
	return nil
}

// Commit runs the commands as package changes does, over the world.
func (w *world) Commit() writ.Middleware { return (&changes.Service{Store: w}).Commit() }

func (w *world) Audit(_ context.Context, e audit.Entry) error {
	w.changes = append(w.changes, e.Action+" "+e.Resource)
	return nil
}

func (w *world) Notify(context.Context) error { return nil }

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

// prices prices models in the world.
type prices struct{ w *world }

func (p prices) Lookup(model, preset string, at time.Time) (toll.Price, bool) {
	price, _, ok := p.Find(model, preset, at)
	return price, ok
}

func (p prices) Find(model, preset string, _ time.Time) (toll.Price, string, bool) {
	price, ok := p.w.prices[preset+"|"+model]
	return price, PricePreset, ok
}

func newService() (*Service, *world) {
	w := newWorld()
	return &Service{Repo: w, Endpoints: w, Runtime: w, Catalog: w, Prices: prices{w}, Syncer: w, Alerts: w, Changes: w,
		Logger: slog.New(slog.DiscardHandler)}, w
}

// patch is a JSON body as a Patch.
type patch string

func (p patch) Fields() (map[string]bool, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(p), &m); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out, nil
}

func (p patch) Apply(v any) error { return json.Unmarshal([]byte(p), v) }

var actor = access.Actor{Member: uuid.NewV7(), Name: "root", Admin: true}

func route(name string, targets ...routing.Target) routing.Route {
	return routing.Route{Name: name, Strategy: routing.StrategyPriority, Targets: targets}
}

func TestRoutes(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	fast, err := s.Create(ctx, actor, route("fast", routing.Target{Provider: "chat", Model: "m"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, actor, route("bad", routing.Target{Provider: "nope", Model: "m"})); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("unknown provider %v", err)
	}
	rerank := route("rank", routing.Target{Provider: "chat", Model: "m"})
	rerank.Kind = routing.KindRerank
	if _, err := s.Create(ctx, actor, rerank); err == nil || !strings.Contains(err.Error(), "no rerank endpoint") {
		t.Errorf("rerank without endpoint %v", err)
	}
	rerank.Targets[0].Provider = "rr"
	if _, err := s.Create(ctx, actor, rerank); err != nil {
		t.Errorf("rerank %v", err)
	}
	stt := route("stt", routing.Target{Provider: "rr", Model: "whisper-1"})
	stt.Kind = routing.KindTranscription
	if _, err := s.Create(ctx, actor, stt); err == nil || !strings.Contains(err.Error(), "no openai endpoint for transcription") {
		t.Errorf("transcription without an openai endpoint %v", err)
	}
	if _, err := s.Create(ctx, actor, route("loop", routing.Target{Route: "loop"})); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("loop %v", err)
	}
	if _, err := s.Create(ctx, actor, routing.Route{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid %v", err)
	}
	outer, err := s.Create(ctx, actor, route("outer", routing.Target{Route: "fast"}))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, "FAST"); err != nil || got.ID != fast.ID {
		t.Errorf("by name %+v %v", got, err)
	}
	if got, err := s.Get(ctx, outer.ID.String()); err != nil || got.Name != "outer" {
		t.Errorf("by ID %+v %v", got, err)
	}
	if list, err := s.List(ctx, page.Query{}); err != nil || len(list.Items) != 3 {
		t.Errorf("list %d %v", len(list.Items), err)
	}
	if rt, list, err := s.Status(ctx, "fast"); err != nil || rt.Name != "fast" || len(list) != 1 {
		t.Errorf("status %v %v", list, err)
	}

	// A route another targets keeps its name and stays.
	if _, err := s.Update(ctx, actor, "fast", patch(`{"name":"quick"}`)); err == nil || !strings.Contains(err.Error(), "change that target first") {
		t.Errorf("rename targeted %v", err)
	}
	if err := s.Delete(ctx, actor, "fast"); err == nil || !strings.Contains(err.Error(), "change that target first") {
		t.Errorf("delete targeted %v", err)
	}
	// Targets are replaced; sticky alone resets the stickiness.
	fastRoute := w.routes[fast.ID]
	fastRoute.Stickiness = routing.Stickiness("auto")
	w.routes[fast.ID] = fastRoute
	got, err := s.Update(ctx, actor, "fast", patch(`{"sticky":true,"targets":[{"provider":"chat","model":"n"}]}`))
	if err != nil || len(got.Targets) != 1 || got.Targets[0].Model != "n" || got.ID != fast.ID {
		t.Fatalf("update %+v %v", got, err)
	}
	if _, err := s.Update(ctx, actor, "fast", patch(`{`)); err == nil {
		t.Error("bad body")
	}
	if _, err := s.Update(ctx, actor, "nope", patch(`{}`)); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	if err := s.Delete(ctx, actor, "outer"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, actor, "outer"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete again %v", err)
	}
	if _, _, err := s.Status(ctx, "outer"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("status of unknown %v", err)
	}
	w.routes[uuid.NewV7()] = route("unserved")
	if _, _, err := s.Status(ctx, "unserved"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("status of unserved %v", err)
	}
	if len(w.changes) != 5 {
		t.Errorf("changes %v", w.changes)
	}
	w.fail = errors.New("down")
	if _, err := s.Get(ctx, "fast"); err != w.fail {
		t.Errorf("failing store %v", err)
	}
}

func TestModels(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	price := &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1}}
	m, err := s.PutModel(ctx, actor, "m", ModelSettings{Price: price, ContextWindow: 1000})
	if err != nil || m.ContextWindow != 1000 {
		t.Fatalf("put %+v %v", m, err)
	}
	if m, err = s.PatchModel(ctx, actor, "m", patch(`{"max_output_tokens":10}`)); err != nil || m.Price == nil || m.ContextWindow != 1000 || m.MaxOutputTokens != 10 {
		t.Errorf("patch %+v %v", m, err)
	}
	if m, err = s.PatchModel(ctx, actor, "m", patch(`{"price":null}`)); err != nil || m.Price != nil {
		t.Errorf("patch price %+v %v", m, err)
	}
	if m, err = s.PatchModel(ctx, actor, "new", patch(`{"context_window":5}`)); err != nil || m.Name != "new" || m.ContextWindow != 5 {
		t.Errorf("patch new %+v %v", m, err)
	}
	if _, err := s.PatchModel(ctx, actor, "new", patch(`{`)); err == nil {
		t.Error("bad body")
	}
	if _, err := s.PutModel(ctx, actor, "m", ModelSettings{ContextWindow: -1}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid %v", err)
	}
	if list, err := s.Models(ctx, page.Query{}); err != nil || len(list.Items) != 2 {
		t.Errorf("list %+v %v", list, err)
	}
	if err := s.DeleteModel(ctx, actor, "new"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteModel(ctx, actor, "new"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete again %v", err)
	}
	if list := s.Unpriced(); list == nil || len(list) != 0 {
		t.Errorf("unpriced %v", list)
	}
	if len(w.changes) != 5 {
		t.Errorf("changes %v", w.changes)
	}
	w.fail = errors.New("down")
	if _, err := s.Models(ctx, page.Query{}); err != w.fail {
		t.Errorf("failing store %v", err)
	}
}

func TestCatalog(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	if sources, n, err := s.CatalogStatus(ctx); err != nil || sources == nil || n != 0 {
		t.Errorf("status %v %d %v", sources, n, err)
	}
	w.info["gpt-x"] = ModelInfo{Context: 100, Output: 10}
	w.models["gpt-x"] = routing.Model{Name: "gpt-x", ContextWindow: 200, MaxOutputTokens: 20}
	w.prices["openai|gpt-y"] = toll.Price{}
	if m, err := s.CatalogModel(ctx, "gpt-x"); err != nil || m.Info == nil || m.Override == nil || m.ContextWindow != 200 || m.MaxOutputTokens != 20 {
		t.Errorf("model %+v %v", m, err)
	}
	if m, err := s.CatalogModel(ctx, "openai/gpt-y"); err != nil || m.Price == nil {
		t.Errorf("priced by its prefix %+v %v", m, err)
	}
	if _, err := s.CatalogModel(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}

	// A first sync spreads without alerting; a change alerts.
	w.reports = []SyncReport{{Source: "litellm", First: true}, {Source: "models.dev", Skipped: true}, {Source: "x", Error: "down"}}
	if reports, err := s.SyncNow(ctx, actor); err != nil || len(reports) != 3 || w.spread != 1 || len(w.events) != 0 {
		t.Errorf("first sync %v %v, spread %d, events %d", reports, err, w.spread, len(w.events))
	}
	w.reports = []SyncReport{{Source: "litellm", Repriced: []string{"gpt-x"}}}
	if _, err := s.Sync(ctx, false); err != nil || w.spread != 2 || len(w.events) != 0 {
		t.Errorf("sync without alerts %v %d", err, len(w.events))
	}
	s.AlertCatalog = true
	if _, err := s.Sync(ctx, false); err != nil || len(w.events) != 1 || !strings.Contains(w.events[0].Text, "1 repriced (gpt-x)") {
		t.Errorf("sync %v %v", err, w.events)
	}
	w.reports = nil
	if reports, err := s.SyncNow(ctx, actor); err != nil || reports == nil || w.spread != 3 {
		t.Errorf("nothing changed %v %v %d", reports, err, w.spread)
	}
	w.syncErr = errors.New("store down")
	if _, err := s.SyncNow(ctx, actor); err != w.syncErr {
		t.Errorf("store error %v", err)
	}
	s.Syncer = nil
	if _, err := s.SyncNow(ctx, actor); !errors.Is(err, ErrSyncOff) {
		t.Errorf("off %v", err)
	}
	if got := strings.Join(w.changes, ","); got != "sync catalog,sync catalog" {
		t.Errorf("changes %s", got)
	}

	s.Catalog, s.Prices = nil, nil
	if _, err := s.CatalogModel(ctx, "openai/gpt-y"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("without catalog and prices %v", err)
	}
	w.fail = errors.New("down")
	if _, _, err := s.CatalogStatus(ctx); err != w.fail {
		t.Errorf("failing store %v", err)
	}
	if _, err := s.CatalogModel(ctx, "gpt-x"); err != w.fail {
		t.Errorf("failing store %v", err)
	}
}

func TestSummary(t *testing.T) {
	r := SyncReport{Source: "litellm", Added: []string{"a", "b", "c", "d", "e", "f"}, Removed: []string{"z"}}
	if got := Summary([]SyncReport{r, {Source: "first", First: true}}); got != "litellm: 6 new (a, b, c, d, e and 1 more), 1 removed (z)" {
		t.Errorf("summary %q", got)
	}
}

func TestCommandsNeedAdmin(t *testing.T) {
	s, w := newService()
	ctx, member := t.Context(), access.Actor{Member: uuid.NewV7()}
	_, cerr := s.Create(ctx, member, route("fast", routing.Target{Provider: "chat", Model: "m"}))
	_, uerr := s.Update(ctx, member, "fast", patch(`{}`))
	derr := s.Delete(ctx, member, "fast")
	_, perr := s.PutModel(ctx, member, "m", ModelSettings{})
	_, merr := s.PatchModel(ctx, member, "m", patch(`{}`))
	dmerr := s.DeleteModel(ctx, member, "m")
	for i, err := range []error{cerr, uerr, derr, perr, merr, dmerr} {
		if !errors.Is(err, writ.ErrForbidden) {
			t.Errorf("command %d: %v", i, err)
		}
	}
	if len(w.changes) != 0 || len(w.routes) != 0 || len(w.models) != 0 {
		t.Errorf("changes %v", w.changes)
	}
}
