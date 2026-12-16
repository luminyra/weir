package personal

import (
	"context"
	"fmt"
	"testing"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/inference"
	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/port/gateway"
)

// localKey is the only key of a gateway without a workspace.
type localKey struct{ key access.Key }

func (k localKey) Key(_ context.Context, id string) (access.Key, error) {
	if k.key.ID != id {
		return access.Key{}, domain.ErrNotFound
	}
	return k.key, nil
}

func (k localKey) Access(ctx context.Context, id string) (gateway.Principal, error) {
	key, err := k.Key(ctx, id)
	member := access.Member{ID: key.MemberID, Name: "local", Role: access.RoleMember}
	return gateway.Principal{Key: &key, Member: member, Application: app.Application{Allowed: []string{"*"}}}, err
}

// newGateway builds an empty gateway for a pool, as the composition root
// does.
func newGateway(t *testing.T, wire *provider.Wire, o gateway.Options) *gateway.Gateway {
	t.Helper()
	r, err := inference.NewRouter(inference.Build(inference.Data{}, wire, nil), inference.RouterOptions{Quota: quota.Reader{}})
	if err != nil {
		t.Fatal(err)
	}
	o.Wire = wire
	gw, err := gateway.New(r, GatewayOptions(o))
	if err != nil {
		t.Fatal(err)
	}
	return gw
}

// openPool opens the pool of st as the composition root does, without
// the admin API.
func openPool(t *testing.T, st *persistence.Store, s Setup, o Options) (*Server, error) {
	t.Helper()
	wire := provider.NewWire()
	s.Store, s.Wire = st, wire
	o.Gateway = newGateway(t, wire, gateway.Options{Keys: st})
	srv, err := Open(t.Context(), s, o)
	if err == nil {
		t.Cleanup(srv.Close)
	}
	return srv, err
}

// build serves the mounted workers without a workspace.
func build(t *testing.T, key seal.APIKey, models []string, mounted map[string][]*plugin) (*Server, error) {
	t.Helper()
	member := access.Member{ID: uuid.NewV7(), Name: "local", Role: access.RoleMember}
	wire := provider.NewWire()
	st, active, err := snapshot(wire, member, models, mounted)
	if err != nil {
		return nil, err
	}
	gw := newGateway(t, wire, gateway.Options{Keys: localKey{access.Key{ID: key.ID, Hash: key.Hash, MemberID: member.ID}}})
	gw.Apply(st)
	return &Server{
		gw: gw, wire: wire, readings: &readings{owner: member},
		pool: published{state: poolapp.State{Owner: member, Models: models}, mounted: mounted, accounts: subscriptions(st, active)},
	}, nil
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
