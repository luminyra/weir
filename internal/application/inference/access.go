// Package inference applies the same admission rules to every model protocol.
package inference

import (
	"context"
	"time"

	"github.com/luminyra/toll/budget"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/core"
)

type Principal struct {
	Limits      map[string][]budget.Limit
	Key         *core.Key
	Member      core.Member
	Application app.Application
}

func (p *Principal) IsAdmin() bool { return p.Key.Admin && p.Member.Role == core.RoleAdmin }
func (p *Principal) Allows(alias string) bool {
	return p.Application.Allows(alias) && p.Key.Allows(alias)
}

type Reader interface {
	Access(ctx context.Context, id string) (Principal, error)
}

// Admit rechecks mutable policy after secret verification, even on cache hits.
func Admit(ctx context.Context, r Reader, verified *core.Key, now time.Time) (*Principal, error) {
	p, err := r.Access(ctx, verified.ID)
	if err != nil {
		return nil, err
	}
	if p.Key == nil || p.Key.ID != verified.ID || p.Key.Hash != verified.Hash || p.Key.ApplicationID != p.Application.ID || p.Key.MemberID != p.Member.ID || !p.Key.Usable(now) || p.Member.Disabled || p.Application.Disabled {
		return nil, core.ErrNotFound
	}
	return &p, nil
}
