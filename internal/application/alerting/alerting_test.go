package alerting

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
	"github.com/luminyra/toll/budget"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// world fakes every port of the alerting services in memory.
type world struct {
	endpoints map[uuid.UUID]alert.Endpoint
	expiring  []access.Key
	events    []alert.Event
	tested    []alert.Endpoint
	changes   []string
	spent     toll.Amount
	emitErr   error
	testErr   error
	fail      error
}

func newWorld() *world { return &world{endpoints: map[uuid.UUID]alert.Endpoint{}} }

func (w *world) AlertEndpoint(_ context.Context, id uuid.UUID) (alert.Endpoint, error) {
	if e, ok := w.endpoints[id]; ok {
		return e, nil
	}
	return alert.Endpoint{}, domain.ErrNotFound
}

func (w *world) AlertEndpointByName(_ context.Context, name string) (alert.Endpoint, error) {
	for _, e := range w.endpoints {
		if e.Name == name {
			return e, nil
		}
	}
	return alert.Endpoint{}, domain.ErrNotFound
}

func (w *world) AlertEndpointsPage(context.Context, page.Query) (page.Page[alert.Endpoint], error) {
	var out page.Page[alert.Endpoint]
	for _, e := range w.endpoints {
		out.Items = append(out.Items, e)
	}
	return out, w.fail
}

func (w *world) CreateAlertEndpoint(_ context.Context, e *alert.Endpoint) error {
	e.ID = uuid.NewV7()
	w.endpoints[e.ID] = *e
	return nil
}

func (w *world) UpdateAlertEndpoint(_ context.Context, e *alert.Endpoint) error {
	w.endpoints[e.ID] = *e
	return nil
}

func (w *world) DeleteAlertEndpoint(_ context.Context, id uuid.UUID) error {
	delete(w.endpoints, id)
	return nil
}

func (w *world) KeysExpiring(context.Context, time.Time, time.Time) ([]access.Key, error) {
	return w.expiring, w.fail
}

func (w *world) Emit(_ context.Context, e alert.Event) error {
	w.events = append(w.events, e)
	return w.emitErr
}

func (w *world) SendTest(_ context.Context, e alert.Endpoint) error {
	w.tested = append(w.tested, e)
	return w.testErr
}

func (w *world) Spent(context.Context, string, budget.Window) (budget.Spend, error) {
	return budget.Spend{Spent: w.spent}, w.fail
}

func (w *world) MemberName(uuid.UUID) string { return "alice" }
func (w *world) SubjectName(string) string   { return "alice" }
func (w *world) Audit(_ context.Context, e audit.Entry) error {
	w.changes = append(w.changes, e.Action+" "+e.Resource)
	return nil
}

func (w *world) Notify(context.Context) error { return nil }

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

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

var quiet = slog.New(slog.DiscardHandler)

func TestSender(t *testing.T) {
	var off *Sender
	off.Emit(t.Context(), alert.Event{})
	w := newWorld()
	s := &Sender{Notifier: w, Logger: quiet}
	w.emitErr = errors.New("full")
	s.Emit(t.Context(), alert.Event{Type: "x"})
	if off.On() || !s.On() || len(w.events) != 1 {
		t.Errorf("events %v", w.events)
	}
}

func TestEndpoints(t *testing.T) {
	w := newWorld()
	s := &Endpoints{Repo: w, Sender: &Sender{Notifier: w, Logger: quiet}, Changes: &changes.Service{Store: w}}
	ctx := t.Context()
	if _, _, err := s.Create(ctx, access.Actor{}, alert.Endpoint{Name: "ops", URL: "https://x", Format: alert.FormatSlack}); !errors.Is(err, writ.ErrForbidden) {
		t.Errorf("not an admin %v", err)
	}
	actor := access.Actor{Member: uuid.NewV7(), Admin: true}
	v, secret, err := s.Create(ctx, actor, alert.Endpoint{Name: "ops", URL: "https://hooks.example.com/x?token=t", Format: alert.FormatStandard})
	if err != nil || !strings.HasPrefix(secret, "whsec_") || !v.HasSecret || v.Secret != "" || strings.Contains(v.URL, "token") || v.Enabled {
		t.Fatalf("create %+v %q %v", v, secret, err)
	}
	if _, _, err := s.Create(ctx, actor, alert.Endpoint{Name: "bad", URL: "x", Format: alert.FormatStandard}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad URL %v", err)
	}
	if _, _, err := s.Create(ctx, actor, alert.Endpoint{Name: "bad", URL: "https://x", Format: alert.FormatStandard, Secret: "nope"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad secret %v", err)
	}
	if got, err := s.Get(ctx, "ops"); err != nil || got.ID != v.ID {
		t.Errorf("by name %+v %v", got, err)
	}
	if got, err := s.Get(ctx, v.ID.String()); err != nil || got.Name != "ops" {
		t.Errorf("by ID %+v %v", got, err)
	}
	if _, err := s.Get(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	if list, err := s.List(ctx, page.Query{}); err != nil || len(list.Items) != 1 || list.Items[0].Secret != "" {
		t.Errorf("list %+v %v", list, err)
	}

	// Another format drops the secret; events are replaced.
	v, secret, err = s.Update(ctx, actor, "ops", patch(`{"format":"slack","events":["key.expiring"]}`))
	if err != nil || secret != "" || v.HasSecret || len(v.Events) != 1 {
		t.Fatalf("update %+v %v", v, err)
	}
	if _, secret, err = s.Update(ctx, actor, "ops", patch(`{"format":"standard"}`)); err != nil || secret == "" {
		t.Errorf("back to standard %q %v", secret, err)
	}
	if _, _, err := s.Update(ctx, actor, "ops", patch(`{"secret":"bad"}`)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad secret %v", err)
	}
	if _, _, err := s.Update(ctx, actor, "ops", patch(`{"url":"x"}`)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad URL %v", err)
	}
	if _, _, err := s.Update(ctx, actor, "ops", patch(`{`)); err == nil {
		t.Error("bad body")
	}
	if _, _, err := s.Update(ctx, actor, "nope", patch(`{}`)); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}

	// A disabled endpoint can be tested before it is enabled.
	if res, err := s.Test(ctx, "ops"); err != nil || !res.OK || len(w.tested) != 1 {
		t.Errorf("test of a disabled endpoint %+v %v", res, err)
	}
	if v, _, err := s.Update(ctx, actor, "ops", patch(`{"enabled":true}`)); err != nil || !v.Enabled {
		t.Fatalf("enable %+v %v", v, err)
	}
	if res, err := s.Test(ctx, "ops"); err != nil || !res.OK {
		t.Errorf("test %+v %v", res, err)
	}
	w.testErr = errors.New("refused")
	if res, err := s.Test(ctx, "ops"); err != nil || res.OK || res.Error != "refused" {
		t.Errorf("failed test %+v %v", res, err)
	}
	if _, err := s.Test(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown %v", err)
	}
	s.Sender = nil
	if _, err := s.Test(ctx, "ops"); err == nil || err.Error() != "alerts are off (alerts.enabled is false)" {
		t.Errorf("off %v", err)
	}
	if err := s.Delete(ctx, actor, "ops"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, actor, "ops"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete again %v", err)
	}
	if got := strings.Join(w.changes, ","); got != "create alert,update alert,update alert,update alert,delete alert" {
		t.Errorf("changes %s", got)
	}
	w.fail = errors.New("down")
	if _, err := s.List(ctx, page.Query{}); err != w.fail {
		t.Errorf("failing store %v", err)
	}
}

func TestSpent(t *testing.T) {
	w := newWorld()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	watch := &Watch{Repo: w, Sender: &Sender{Notifier: w}, Tracker: w, Names: w, Levels: []int{100, 80}, Logger: quiet,
		Now: func() time.Time { return now }}
	b := budget.Budget{Subject: "member:x", Limits: []budget.Limit{{Window: budget.Day, Max: 10}, {Window: budget.Week, Max: 0}}}
	w.spent = 9
	watch.Spent(t.Context(), []budget.Budget{b, {Subject: "none"}, {Subject: "resources:x", Limits: b.Limits}})
	if len(w.events) != 1 || !strings.Contains(w.events[0].Text, "80%") {
		t.Fatalf("events %+v", w.events)
	}
	// The subject is not checked again at once.
	watch.Spent(t.Context(), []budget.Budget{b})
	if len(w.events) != 1 {
		t.Errorf("checked again %d", len(w.events))
	}
	now = now.Add(spendCheckInterval)
	w.spent = 5
	watch.Spent(t.Context(), []budget.Budget{b})
	if len(w.events) != 1 {
		t.Errorf("below the levels %d", len(w.events))
	}
	now = now.Add(spendCheckInterval)
	w.fail = errors.New("down")
	watch.Spent(t.Context(), []budget.Budget{b})
	watch.Tracker = nil
	now = now.Add(spendCheckInterval)
	watch.Spent(t.Context(), []budget.Budget{b})
	if len(w.events) != 1 {
		t.Errorf("events %d", len(w.events))
	}
}

func TestKeysExpiring(t *testing.T) {
	w := newWorld()
	watch := &Watch{Repo: w, Sender: &Sender{Notifier: w}, Names: w, Logger: quiet}
	at := time.Now().Add(time.Hour)
	w.expiring = []access.Key{{ID: "k1", Name: "laptop", ExpiresAt: &at}}
	watch.KeysExpiring(t.Context())
	if len(w.events) != 0 {
		t.Error("alerted without a warning")
	}
	watch.KeyExpiryWarning = 24 * time.Hour
	watch.KeysExpiring(t.Context())
	if len(w.events) != 1 || w.events[0].Type != alert.KeyExpiring {
		t.Fatalf("events %+v", w.events)
	}
	w.fail = errors.New("down")
	watch.KeysExpiring(t.Context())
	if len(w.events) != 1 {
		t.Errorf("events %d", len(w.events))
	}
}

func TestQuotaRead(t *testing.T) {
	w := newWorld()
	watch := &Watch{Sender: &Sender{Notifier: w}, QuotaThreshold: 90}
	now := time.Now()
	balance := 4.0
	q := upstream.Quota{Provider: "p", Credential: "c", ReadAt: &now, Balance: &balance,
		Windows: []upstream.QuotaWindow{{Name: "5h", Used: 95, Limit: 100}, {Name: "week", Used: 10, Limit: 100}}}
	watch.QuotaRead(t.Context(), upstream.QuotaSource{LowBalance: 5}, upstream.Quota{}, q)
	if len(w.events) != 2 {
		t.Fatalf("events %+v", w.events)
	}
	watch.QuotaRead(t.Context(), upstream.QuotaSource{}, upstream.Quota{}, upstream.Quota{})
	watch.Sender = nil
	watch.QuotaRead(t.Context(), upstream.QuotaSource{LowBalance: 5}, upstream.Quota{}, q)
	if len(w.events) != 2 {
		t.Errorf("events %d", len(w.events))
	}
}

func TestPeriod(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC) // Jan 1 in Shanghai
	five := budget.Rolling(5 * time.Hour)
	for _, tc := range []struct {
		w    budget.Window
		loc  *time.Location
		want string
	}{
		{budget.Day, nil, "2026-12-31"},
		{budget.Day, shanghai, "2027-01-01"},
		{budget.Week, time.UTC, "2026-W53"},
		{budget.Month, shanghai, "2027-01"},
		{five, time.UTC, now.Truncate(5 * time.Hour).Format(time.RFC3339)},
	} {
		if got := period(tc.w, now, tc.loc); got != tc.want {
			t.Errorf("period(%s, %v) = %q, want %q", tc.w, tc.loc, got, tc.want)
		}
	}
	if period(budget.Window{}, now, nil) != "" {
		t.Error("invalid window has a period")
	}
}

func TestDue(t *testing.T) {
	w := &Watch{}
	now := time.Now()
	if !w.due("s", now) || w.due("s", now.Add(time.Second)) || !w.due("s", now.Add(spendCheckInterval)) {
		t.Error("checks not spaced")
	}
}
