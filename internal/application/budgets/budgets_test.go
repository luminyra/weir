package budgets

import (
	"context"
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/toll/budget"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/spend"
)

// world fakes every port of the service in memory.
type world struct {
	budgets map[string]spend.Budget
	member  access.Member
	project access.Project
	key     access.Key
	app     app.Application
	changes []string
	txs     int
	fail    error
}

func (w *world) Budget(_ context.Context, subject string) (spend.Budget, error) {
	if w.fail != nil {
		return spend.Budget{}, w.fail
	}
	if b, ok := w.budgets[subject]; ok {
		return b, nil
	}
	return spend.Budget{}, domain.ErrNotFound
}

func (w *world) BudgetsPage(context.Context, page.Query) (page.Page[spend.Budget], error) {
	var out page.Page[spend.Budget]
	for _, b := range w.budgets {
		out.Items = append(out.Items, b)
	}
	return out, nil
}

func (w *world) PutBudget(_ context.Context, b *spend.Budget) error {
	w.budgets[b.Subject] = *b
	return nil
}

func (w *world) DeleteBudget(_ context.Context, subject string) error {
	if _, ok := w.budgets[subject]; !ok {
		return domain.ErrNotFound
	}
	delete(w.budgets, subject)
	return nil
}

func (w *world) Key(_ context.Context, id string) (access.Key, error) {
	if id == w.key.ID {
		return w.key, nil
	}
	return access.Key{}, domain.ErrNotFound
}

func (w *world) Application(_ context.Context, ref string) (app.Application, error) {
	if ref == w.app.Name || ref == w.app.ID.String() {
		return w.app, nil
	}
	return app.Application{}, domain.ErrNotFound
}

func (w *world) Member(_ context.Context, ref string) (access.Member, error) {
	if ref == w.member.Name || ref == w.member.ID.String() {
		return w.member, nil
	}
	return access.Member{}, domain.ErrNotFound
}

func (w *world) Project(_ context.Context, ref string) (access.Project, error) {
	if ref == w.project.Name || ref == w.project.ID.String() {
		return w.project, nil
	}
	return access.Project{}, domain.ErrNotFound
}

func (w *world) Spent(_ context.Context, _ string, win budget.Window) (budget.Spend, error) {
	if win != budget.Day {
		return budget.Spend{}, errors.New("unknown")
	}
	return budget.Spend{Spent: 5, Reserved: 1}, nil
}

func (w *world) Audit(_ context.Context, e audit.Entry) error {
	w.changes = append(w.changes, e.Action+" "+e.Resource+" "+e.ResourceID)
	return nil
}

func (w *world) Notify(context.Context) error { return nil }

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error {
	w.txs++
	return fn(ctx)
}

func newService() (*Service, *world) {
	w := &world{budgets: map[string]spend.Budget{},
		member:  access.Member{ID: uuid.NewV7(), Name: "alice"},
		project: access.Project{ID: uuid.NewV7(), Name: "search"},
		app:     app.Application{ID: uuid.NewV7(), Name: "tool"},
		key:     access.Key{ID: "k1", Name: "laptop"}}
	w.key.MemberID, w.key.ApplicationID, w.key.ProjectID = w.member.ID, w.app.ID, &w.project.ID
	return &Service{Repo: w, Directory: w, Tracker: w, Changes: &changes.Service{Store: w}}, w
}

func TestSubjects(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	for ref, want := range map[string]string{
		"member:alice":     "member:" + w.member.ID.String(),
		"project:search":   "project:" + w.project.ID.String(),
		"application:tool": "application:" + w.app.ID.String(),
		"key:k1":           "key:k1",
	} {
		if got, name, err := s.Subject(ctx, ref); err != nil || got != want || name == "" {
			t.Errorf("%s: %q %q %v", ref, got, name, err)
		}
	}
	for _, ref := range []string{"member", "member:", "team:x"} {
		if _, _, err := s.Subject(ctx, ref); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", ref, err)
		}
	}
	for _, ref := range []string{"member:bob", "project:x", "application:x", "key:x"} {
		if _, _, err := s.Subject(ctx, ref); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v", ref, err)
		}
	}
}

func TestBudgets(t *testing.T) {
	s, w := newService()
	ctx := t.Context()
	actor := access.Actor{Member: uuid.NewV7(), Admin: true}
	if _, err := s.Put(ctx, access.Actor{}, "member:alice", []spend.Limit{{Window: "day", Max: 1}}); !errors.Is(err, writ.ErrForbidden) || w.txs != 0 {
		t.Errorf("not an admin %v", err)
	}
	if err := s.Delete(ctx, access.Actor{}, "member:alice"); !errors.Is(err, writ.ErrForbidden) {
		t.Errorf("not an admin %v", err)
	}
	if _, err := s.Put(ctx, actor, "member:alice", nil); err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Errorf("no limits %v", err)
	}
	if _, err := s.Put(ctx, actor, "member:alice", []spend.Limit{{Window: "year", Max: 1}}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad window %v", err)
	}
	if _, err := s.Put(ctx, actor, "member:bob", []spend.Limit{{Window: "day", Max: 1}}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown subject %v", err)
	}
	v, err := s.Put(ctx, actor, "member:alice", []spend.Limit{{Window: "day", Max: 10}, {Window: "week", Max: 50}})
	if err != nil || v.Name != "alice" || len(v.Limits) != 2 || *v.Limits[0].Spent != 5 || *v.Limits[0].Reserved != 1 || v.Limits[1].Spent != nil {
		t.Fatalf("put %+v %v", v, err)
	}
	if v, err := s.Get(ctx, "member:alice"); err != nil || v.Subject != "member:"+w.member.ID.String() || len(v.Limits) != 2 {
		t.Errorf("get %+v %v", v, err)
	}
	if v, err := s.Get(ctx, "project:search"); err != nil || len(v.Limits) != 0 || v.Limits == nil {
		t.Errorf("no budget %+v %v", v, err)
	}
	if _, err := s.Get(ctx, "project:x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	w.budgets["member:gone"] = spend.Budget{Subject: "member:gone", Limits: []spend.Limit{{Window: "day", Max: 1}}}
	list, err := s.List(ctx, page.Query{})
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
	names := map[string]string{}
	for _, v := range list.Items {
		names[v.Subject] = v.Name
	}
	if names["member:gone"] != "" || names["member:"+w.member.ID.String()] != "alice" {
		t.Errorf("names %v", names)
	}
	mine, err := s.OfKey(ctx, w.key)
	if err != nil || len(mine) != 1 || mine[0].Subject != "member:"+w.member.ID.String() {
		t.Errorf("of key %+v %v", mine, err)
	}
	if err := s.Delete(ctx, actor, "member:alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, actor, "member:alice"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete again %v", err)
	}
	if err := s.Delete(ctx, actor, "nope"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad subject %v", err)
	}
	if len(w.changes) != 2 || w.changes[0] != "put budget member:"+w.member.ID.String() || !s.Enabled() {
		t.Errorf("changes %v", w.changes)
	}

	// Without a tracker, limits show no spending.
	s.Tracker = nil
	w.budgets["key:k1"] = spend.Budget{Subject: "key:k1", Limits: []spend.Limit{{Window: "day", Max: 1}}}
	if v, err := s.Get(ctx, "key:k1"); err != nil || v.Limits[0].Spent != nil || s.Enabled() {
		t.Errorf("without tracker %+v %v", v, err)
	}
	w.fail = errors.New("down")
	if _, err := s.Get(ctx, "key:k1"); err != w.fail {
		t.Errorf("failing store %v", err)
	}
	if _, err := s.List(ctx, page.Query{}); err != w.fail {
		t.Errorf("failing list %v", err)
	}
	if _, err := s.OfKey(ctx, w.key); err != w.fail {
		t.Errorf("failing key %v", err)
	}
}
