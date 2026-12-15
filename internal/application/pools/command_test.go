package pools

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/weir/internal/domain/pool"
)

type fake struct {
	Repository
	stored State
}

func (f fake) PrivatePools(context.Context, access.Key) (State, error) { return f.stored, nil }
func (f fake) ReplaceMembership(context.Context, State, string) (int64, error) {
	return 0, errors.New("database down")
}
func TestStartupAndFailedChange(t *testing.T) {
	ctx := t.Context()
	seed := pool.Selection{"codex": {}}
	plan, err := Plan(ctx, fake{}, access.Key{}, nil, seed)
	if err != nil || len(plan.Members["codex"]) != 0 || len(plan.Members["claude"]) != 1 || len(seed) != 1 {
		t.Fatal(plan, err)
	}
	plan.Revision = 2
	repo := fake{stored: plan}
	if _, err := Plan(ctx, repo, access.Key{}, nil, pool.Selection{"codex": {"other"}}); err == nil {
		t.Fatal("startup overrode stored selection")
	}
	after, err := (Commands{Store: repo}).Change(ctx, plan, "claude", "default", false)
	if err == nil || len(after.Members["claude"]) != 1 || len(plan.Members["claude"]) != 1 {
		t.Fatal(after, err)
	}
}
