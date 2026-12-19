package inference

import (
	"context"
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
		{"canceled", 499, 0, "budget pending"},                        // stream cut, usage unknown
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
