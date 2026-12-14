//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/store"
	"github.com/luminyra/weir/internal/store/dbtest"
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
	rows := []store.Usage{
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
	recent, err := st.UsagePage(ctx, nil, store.PageQuery{})
	if err != nil || len(recent.Items) != 2 {
		t.Errorf("left %d rows, %v", len(recent.Items), err)
	}
	// Creating future partitions still works.
	if _, err := st.EnsurePartitions(ctx, 3); err != nil {
		t.Error(err)
	}
}
