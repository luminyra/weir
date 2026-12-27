//go:build integration

package weir

import (
	"context"
	"testing"
	"time"

	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/toll/budget"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
)

func TestResourceBudgetKeepsWindowsOnly(t *testing.T) {
	db, _ := dbtest.Store(t)
	store, err := budgetStore(db, telemetry.New())
	if err != nil {
		t.Fatal(err)
	}
	tr, err := budget.New(store, budget.Config{SweepInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	now := time.Now()
	const resource = "resources:test"
	limits := []budget.Limit{{Window: budget.Day, Max: 20}}
	h, err := tr.Reserve(t.Context(), "r", []budget.Budget{{Subject: resource, Limits: limits}, {Subject: "member:m", Limits: limits}}, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Settle(t.Context(), 13); err != nil {
		t.Fatal(err)
	}
	if actual, err := tr.Spent(t.Context(), resource, budget.Day); err != nil || actual.Spent != 13 || actual.Reserved != 0 {
		t.Fatalf("resource window %+v, %v", actual, err)
	}
	history, err := tr.Report(t.Context(), now.Add(-time.Hour), now.Add(time.Hour), "")
	if err != nil || len(history) != 1 || history[0].Subject != "member:m" || history[0].Spent != 13 {
		t.Fatalf("hourly history %+v, %v", history, err)
	}
}

// The statements of a budgeted request are spans of its trace, a fixed
// number however many budgets it has, and none when it is not sampled.
func TestBudgetStatementsFollowTheRequestsSample(t *testing.T) {
	db, _ := dbtest.Store(t)
	run := func(ratio float64, id string, subjects ...string) (inTrace, outside int) {
		t.Helper()
		spans := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans), sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))))
		store, err := budgetStore(db, telemetry.New(telemetry.WithTracerProvider(tp)))
		if err != nil {
			t.Fatal(err)
		}
		tr, err := budget.New(store, budget.Config{SweepInterval: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tr.Close() })
		ctx, root := tp.Tracer("test").Start(t.Context(), "request")
		var budgets []budget.Budget
		for _, s := range subjects {
			budgets = append(budgets, budget.Budget{Subject: s, Limits: []budget.Limit{{Window: budget.Day, Max: 1000}, {Window: budget.Month, Max: 9000}}})
		}
		if _, err := tr.Reserve(ctx, id, budgets, 10); err != nil {
			t.Fatal(err)
		}
		if err := tr.Settle(context.WithoutCancel(ctx), id, 7); err != nil {
			t.Fatal(err)
		}
		root.End()
		for _, s := range spans.Ended() {
			switch {
			case s.Name() == "request":
			case s.SpanContext().TraceID() == root.SpanContext().TraceID():
				inTrace++
			default:
				outside++
			}
		}
		return inTrace, outside
	}
	one, outside := run(1, "r1", "member:a")
	if one == 0 || one > 15 || outside != 0 {
		t.Errorf("one budget: %d spans in the trace, %d outside", one, outside)
	}
	if many, outside := run(1, "r2", "member:a", "project:p", "application:x", "key:k"); many != one || outside != 0 {
		t.Errorf("four budgets: %d spans in the trace, %d outside, want %d", many, outside, one)
	}
	if in, outside := run(0, "r3", "member:a"); in+outside != 0 {
		t.Errorf("not sampled: %d spans", in+outside)
	}
	t.Logf("%d statements a request", one)
}
