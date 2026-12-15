package personal

import (
	"context"
	"fmt"
	"math"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/seal"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/port/gateway"
)

func (k localKey) Access(ctx context.Context, id string) (gateway.Principal, error) {
	key, err := k.Key(ctx, id)
	return gateway.Principal{Key: &key, Member: access.Member{ID: key.MemberID, Name: "local", Role: access.RoleMember}, Application: app.Application{Allowed: []string{"*"}}}, err
}

type localKey struct{ key access.Key }

func (k localKey) Key(_ context.Context, id string) (access.Key, error) {
	if k.key.ID != id {
		return access.Key{}, domain.ErrNotFound
	}
	return k.key, nil
}

func build(key seal.APIKey, models []string, plugins map[string][]*plugin) (*server, error) {
	member := access.Member{ID: uuid.NewV7(), Name: "local", Role: access.RoleMember}
	st, active, err := snapshot(member, models, plugins)
	if err != nil {
		return nil, err
	}
	// The pool size changes at runtime. The gateway excludes tried targets
	// and still enforces its retry budget.
	g, err := gateway.New(st, gateway.Options{Keys: localKey{access.Key{ID: key.ID, Hash: key.Hash, MemberID: member.ID}}, MaxAttempts: math.MaxInt, Version: "personal"})
	if err != nil {
		return nil, err
	}
	return &server{Gateway: g, member: member, accounts: subscriptions(st, active)}, nil
}

func pools(home string, plugins map[string]*plugin, refs []string) (map[string][]*plugin, error) {
	out := map[string][]*plugin{}
	seen := map[string]bool{}
	for _, ref := range refs {
		id, name, err := splitProfile(ref)
		if err != nil {
			return nil, err
		}
		base := plugins[id]
		if base == nil {
			return nil, fmt.Errorf("unknown account provider %q", id)
		}
		key := id + ":" + name
		if seen[key] {
			return nil, fmt.Errorf("duplicate account %q", key)
		}
		seen[key] = true
		p := newPlugin(base.file, base.dialect)
		p.home, p.profile = home, name
		if err := p.checkProfile(); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	for id, p := range plugins {
		if len(out[id]) == 0 {
			out[id] = []*plugin{p}
		}
	}
	return out, nil
}
