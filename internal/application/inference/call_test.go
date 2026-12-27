package inference

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/conc"
	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/usage"
)

type records []usage.Record

func (s *records) Record(r usage.Record) { *s = append(*s, r) }

func TestResourceLimits(t *testing.T) {
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	id := uuid.NewV7()
	p := &Principal{Key: &access.Key{ID: "key", EndUsers: true, ApplicationID: id}, Application: app.Application{ID: id},
		Limits: map[string][]budget.Limit{spend.Subject(spend.SubjectResources, id.String()): {{Window: budget.Day, Max: 10}}}}
	var sink records
	spendFor := func(user, resource, session string) error {
		c := Begin(p, &usage.Record{ID: uuid.NewV7(), CreatedAt: time.Now(), Status: 200, EndUser: user, Session: session, Cost: 7})
		c.NameResource(resource)
		if err := c.Reserve(t.Context(), tracker, 7); err != nil {
			return err
		}
		_, err := c.Finish(t.Context(), time.Now(), &sink, nil)
		return err
	}
	for _, pair := range [][2]string{{"u1", "r1"}, {"u1", "r2"}, {"u2", "r1"}} {
		if err := spendFor(pair[0], pair[1], "s1"); err != nil {
			t.Fatal(err)
		}
	}
	p.Key.ID = "rotated"
	if err := spendFor("u1", "r1", "s2"); !errors.As(err, new(*budget.Exceeded)) {
		t.Fatalf("expected the same limit across keys and sessions, got %v", err)
	}
}

func TestOneSettlementPerAdmission(t *testing.T) {
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	p := &Principal{Key: &access.Key{ID: "key"}, Application: app.Application{ID: uuid.NewV7()}}
	sub := spend.Subject(spend.SubjectApplication, p.Application.ID.String())
	var sink records
	for _, kind := range []string{"", "", "uncertain", "refused"} {
		r := &usage.Record{ID: uuid.NewV7(), CreatedAt: time.Now(), RequestID: "same-client-id", ErrorKind: kind, Status: 502}
		if kind == "" {
			r.Status = 200
			r.Cost = 10
		}
		call := Begin(p, r)
		call.Budgets = []budget.Budget{{Subject: sub, Limits: []budget.Limit{{Window: budget.Day, Max: 1000}}}}
		if err := call.Reserve(t.Context(), tracker, 50); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		notified := make(chan bool, 2)
		onSpend := func(ctx context.Context, _ []budget.Budget) { _, ok := ctx.Deadline(); notified <- ok }
		for range 2 {
			if _, err := call.Finish(ctx, time.Now(), &sink, onSpend); err != nil {
				t.Fatal(err)
			}
		}
		if r.Cost > 0 && !<-notified {
			t.Error("unbounded spend notification")
		}
	}
	spent, err := tracker.Spent(t.Context(), sub, budget.Day)
	if err != nil || spent.Spent != 20 || spent.Reserved != 50 || len(sink) != 4 {
		t.Fatalf("settlement %+v (%d records) %v", spent, len(sink), err)
	}
}

func TestFullQueueRunsTaskSynchronously(t *testing.T) {
	pool := conc.NewPool(1, 1)
	defer pool.Close()
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	if err := pool.TrySubmit(func() { close(started); <-release }); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := pool.TrySubmit(func() {}); err != nil {
		t.Fatal(err)
	}
	ran := false
	submit(pool, t.Context(), time.Second, func(ctx context.Context) { _, ran = ctx.Deadline() })
	if !ran {
		t.Fatal("lost task")
	}
}

// A panic must neither end the process nor fail the pool, which would run
// all later work on the requests.
func TestBackgroundSurvivesPanic(t *testing.T) {
	pool := conc.NewPool(1, 1)
	submit(pool, t.Context(), time.Second, func(context.Context) { panic("boom") })
	ran := false
	if err := pool.Submit(t.Context(), func() { ran = true }); err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil || !ran {
		t.Fatalf("ran %v, %v", ran, err)
	}
}

func TestDrainWaitsForBackground(t *testing.T) {
	for range 2 { // It works again after a drain.
		var done atomic.Bool
		release := make(chan struct{})
		Background(t.Context(), time.Minute, func(context.Context) { <-release; done.Store(true) })
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		go func() { time.Sleep(20 * time.Millisecond); close(release) }()
		if err := Drain(t.Context()); err != nil || !done.Load() {
			t.Fatalf("done %v, %v", done.Load(), err)
		}
		if err := Drain(ended); err != nil {
			t.Fatalf("nothing to drain: %v", err)
		}
	}
	release := make(chan struct{})
	defer close(release)
	Background(t.Context(), time.Minute, func(context.Context) { <-release })
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if err := Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

// A lost concurrency lease ends a request in one of these records; the hold
// is released only when the upstream never got the request.
func TestSlotLossSettlement(t *testing.T) {
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	p := &Principal{Key: &access.Key{ID: "key"}, Application: app.Application{ID: uuid.NewV7()}}
	sub := spend.Subject(spend.SubjectApplication, p.Application.ID.String())
	for _, tc := range []struct {
		kind   string
		status int
		cost   int64
		want   string
	}{
		{"caller_concurrency_unavailable", 503, 0, "budget released"}, // lost before sending
		{"uncertain", 503, 0, "budget pending"},                       // sent, no answer
		{"canceled", 499, 0, "budget released"},                       // client left before a provider was called
		{"canceled", 499, 7, "budget settled"},                        // stream cut, usage known
		{"stream", 200, 0, "budget pending"},                          // a stream that broke off
		{"credential_lease_lost", 200, 0, "budget pending"},           // credential lease lost mid-stream
	} {
		r := &usage.Record{ID: uuid.NewV7(), CreatedAt: time.Now(), ErrorKind: tc.kind, Status: tc.status}
		r.Cost = toll.Amount(tc.cost)
		call := Begin(p, r)
		call.Budgets = []budget.Budget{{Subject: sub, Limits: []budget.Limit{{Window: budget.Day, Max: 1000}}}}
		if err := call.Reserve(t.Context(), tracker, 50); err != nil {
			t.Fatal(err)
		}
		event, err := call.Finish(t.Context(), time.Now(), nil, nil)
		if err != nil || event != tc.want {
			t.Errorf("%s/%d: %q %v, want %q", tc.kind, tc.cost, event, err, tc.want)
		}
	}
}

// A dearer target raises what the call holds; settling charges the cost
// once and frees the rest.
func TestReserveRaises(t *testing.T) {
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer tracker.Close()
	p := &Principal{Key: &access.Key{ID: "key"}, Application: app.Application{ID: uuid.NewV7()}}
	sub := spend.Subject(spend.SubjectApplication, p.Application.ID.String())
	expect := func(step string, spent, reserved toll.Amount) {
		t.Helper()
		s, err := tracker.Spent(t.Context(), sub, budget.Day)
		if err != nil || s.Spent != spent || s.Reserved != reserved {
			t.Errorf("%s: %+v %v", step, s, err)
		}
	}
	begin := func(kind string, status int, cost toll.Amount) *Call {
		r := &usage.Record{ID: uuid.NewV7(), CreatedAt: time.Now(), ErrorKind: kind, Status: status, Cost: cost}
		call := Begin(p, r)
		call.Budgets = []budget.Budget{{Subject: sub, Limits: []budget.Limit{{Window: budget.Day, Max: 1000}}}}
		return call
	}
	reserve := func(call *Call, amounts ...toll.Amount) {
		t.Helper()
		for _, a := range amounts {
			if err := call.Reserve(t.Context(), tracker, a); err != nil {
				t.Fatal(err)
			}
		}
	}
	call := begin("", 200, 70)
	reserve(call, 50, 200, 100, 300)
	expect("raised", 0, 300)
	if err := call.Reserve(t.Context(), tracker, 1001); err == nil {
		t.Error("raised beyond the limit")
	}
	expect("refused", 0, 300)
	if _, err := call.Finish(t.Context(), time.Now(), nil, nil); err != nil {
		t.Error(err)
	}
	expect("settled", 70, 0)

	call = begin("server", 500, 0)
	reserve(call, 50, 200)
	if event, err := call.Finish(t.Context(), time.Now(), nil, nil); err != nil || event != "budget released" {
		t.Error(event, err)
	}
	expect("released", 70, 0)

	call = begin("uncertain", 502, 0)
	reserve(call, 50, 200)
	if event, err := call.Finish(t.Context(), time.Now(), nil, nil); err != nil || event != "budget pending" {
		t.Error(event, err)
	}
	expect("pending", 70, 200)
}
