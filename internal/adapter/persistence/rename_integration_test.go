//go:build integration

package persistence_test

import (
	"testing"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/routing"
)

// RenameTargets moves only the targets that name the old provider, in
// any case, and keeps the targets' order and other members.
func TestRenameTargets(t *testing.T) {
	_, s := dbtest.Store(t)
	ctx := t.Context()
	r := routing.Route{Name: "chat", Kind: routing.KindChat, Strategy: routing.StrategyPriority, Targets: []routing.Target{
		{Provider: "Relay", Model: "a", Priority: 2}, {Provider: "other", Model: "b"}, {Route: "nested"}}}
	if err := s.CreateRoute(ctx, &r); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RenameTargets(ctx, "relay", "relay-main"); err != nil || n != 1 {
		t.Fatalf("rename %d %v", n, err)
	}
	got, err := s.Route(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Targets[0].Provider != "relay-main" || got.Targets[0].Priority != 2 || got.Targets[1].Provider != "other" || got.Targets[2].Route != "nested" {
		t.Errorf("targets %+v", got.Targets)
	}
	if n, err := s.RenameTargets(ctx, "nobody", "x"); err != nil || n != 0 {
		t.Errorf("no match %d %v", n, err)
	}
}
