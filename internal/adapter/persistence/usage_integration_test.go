//go:build integration

package persistence_test

import (
	"context"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/application/reports"
)

func TestDropUsageBefore(t *testing.T) {
	ctx := context.Background()
	db, st := dbtest.Store(t)
	// Partitions for two old months, and an old row in the default
	// partition.
	for _, ddl := range []string{
		`CREATE TABLE usage_logs_202501 PARTITION OF usage_logs FOR VALUES FROM ('2025-01-01 00:00:00Z') TO ('2025-02-01 00:00:00Z')`,
		`CREATE TABLE usage_logs_202502 PARTITION OF usage_logs FOR VALUES FROM ('2025-02-01 00:00:00Z') TO ('2025-03-01 00:00:00Z')`,
	} {
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	rows := []persistence.Usage{
		{ID: uuid.NewV7(), CreatedAt: time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC), Route: "m"},
		{ID: uuid.NewV7(), CreatedAt: time.Date(2025, 2, 10, 0, 0, 0, 0, time.UTC), Route: "m"},
		{ID: uuid.NewV7(), CreatedAt: time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC), Route: "m"}, // default partition
		{ID: uuid.NewV7(), CreatedAt: time.Now().UTC(), Route: "m"},
	}
	if err := st.InsertUsage(ctx, rows); err != nil {
		t.Fatal(err)
	}
	// A cutoff in mid-February keeps February.
	dropped, err := st.DropUsageBefore(ctx, time.Date(2025, 2, 15, 0, 0, 0, 0, time.UTC))
	if err != nil || !slices.Equal(dropped, []string{"usage_logs_202501"}) {
		t.Fatalf("dropped %v, %v", dropped, err)
	}
	recent, err := st.UsagePage(ctx, reports.UsageFilter{}, page.Query{})
	if err != nil || len(recent.Items) != 2 {
		t.Errorf("left %d rows, %v", len(recent.Items), err)
	}
	// Creating future partitions still works.
	if _, err := st.EnsurePartitions(ctx, 3); err != nil {
		t.Error(err)
	}
}

func TestUsageSessions(t *testing.T) {
	ctx := context.Background()
	_, st := dbtest.Store(t)
	now := time.Now().UTC()
	rows := []persistence.Usage{
		{ID: uuid.NewV7(), CreatedAt: now, Route: "m", Session: "s1", Cost: 10},
		{ID: uuid.NewV7(), CreatedAt: now, Route: "m", Session: "s1", Cost: 5},
		{ID: uuid.NewV7(), CreatedAt: now, Route: "e", Session: "s2", Cost: 1},
		{ID: uuid.NewV7(), CreatedAt: now, Route: "m", TraceID: "4bf92f3577b34da6a3ce929d0e0e4736"},
	}
	if err := st.InsertUsage(ctx, rows); err != nil {
		t.Fatal(err)
	}
	q := reports.UsageQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), By: reports.BySession}
	sum, err := st.SummarizeUsage(ctx, q)
	if err != nil || len(sum) != 3 || sum[0].Group != "s1" || sum[0].Requests != 2 || sum[0].Cost != 15 {
		t.Fatalf("by session %+v %v", sum, err)
	}
	q.By, q.Session = reports.ByRoute, "s2"
	if sum, _ := st.SummarizeUsage(ctx, q); len(sum) != 1 || sum[0].Group != "e" {
		t.Errorf("one session by route %+v", sum)
	}
	session, err := st.UsagePage(ctx, reports.UsageFilter{Session: "s1"}, page.Query{})
	if err != nil || len(session.Items) != 2 || session.Items[0].Session != "s1" {
		t.Errorf("recent of a session %+v %v", session.Items, err)
	}
	if all, _ := st.UsagePage(ctx, reports.UsageFilter{}, page.Query{}); len(all.Items) != 4 {
		t.Errorf("recent of all: %d", len(all.Items))
	}
	traced, err := st.UsagePage(ctx, reports.UsageFilter{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736"}, page.Query{})
	if err != nil || len(traced.Items) != 1 || traced.Items[0].TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("recent of a trace %+v %v", traced.Items, err)
	}
}
