// Package inference applies the same admission rules to every model protocol.
package inference

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
)

type Principal struct {
	Limits      map[string][]budget.Limit
	Key         *access.Key
	Member      access.Member
	Application app.Application
	// Ward is who signed in with a ward access token instead of a key;
	// Key is then a stand-in with the member's admin right alone.
	Ward    *access.Identity
	Console bool
	// ReadsUsage lets a ward identity read the usage of the application
	// linked to its app. One that may do nothing else has no Member.
	ReadsUsage bool
}

func (p *Principal) IsAdmin() bool { return p.Key.Admin && p.Member.Role == access.RoleAdmin }
func (p *Principal) Allows(alias string) bool {
	return p.Application.Allows(alias) && p.Key.Allows(alias)
}

type Reader interface {
	Access(ctx context.Context, id string) (Principal, error)
}

// Admit rechecks mutable policy after secret verification, even on cache hits.
func Admit(ctx context.Context, r Reader, verified *access.Key, now time.Time) (*Principal, error) {
	p, err := r.Access(ctx, verified.ID)
	if err != nil {
		return nil, err
	}
	if p.Key == nil || p.Key.ID != verified.ID || p.Key.Hash != verified.Hash || p.Key.ApplicationID != p.Application.ID || p.Key.MemberID != p.Member.ID || !p.Key.Usable(now) || p.Member.Disabled || p.Application.Disabled {
		return nil, domain.ErrNotFound
	}
	return &p, nil
}

// ErrUnavailable reports that keys cannot be checked because the key
// store does not answer.
var ErrUnavailable = errors.New("key store unavailable")

// ErrSlotLost ends an in-flight request whose shared capacity lease was lost.
var ErrSlotLost = errors.New("concurrency lease lost")
