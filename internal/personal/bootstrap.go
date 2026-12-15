package personal

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain/access"

	store "github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/application/apps"
	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain/pool"
	"github.com/luminyra/weir/internal/port/gateway"
)

// The legacy selection is read only when explicitly requested. Never accept
// paths, login material or executable names from imported data.
func seedSelection(refs []string, path string) (pool.Selection, error) {
	seed := pool.Selection{}
	if path != "" {
		if len(refs) > 0 {
			return nil, errors.New("choose either -account or -import-pool")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &seed) != nil || seed == nil {
			return nil, errors.New("invalid legacy pool")
		}
		for id, names := range seed {
			if id == "" || strings.ContainsAny(id, ":/\\") || names == nil {
				return nil, errors.New("invalid legacy pool entry")
			}
		}
	}
	for _, ref := range refs {
		id, name, err := splitProfile(ref)
		if err != nil {
			return nil, err
		}
		seed[id] = append(seed[id], name)
	}
	return seed, nil
}

type startup struct {
	st       *store.Store
	recorder gateway.Recorder
	wards    apps.Wards // nil without ward.address
	seed     pool.Selection
	preview  io.Writer
}

func (b startup) prepare(ctx context.Context, home string, key access.Key, models []string, plugins map[string]*plugin) (poolapp.State, map[string][]*plugin, error) {
	plan, err := poolapp.Plan(ctx, b.st, key, models, b.seed)
	if err != nil {
		return plan, nil, err
	}
	mounted := map[string][]*plugin{}
	var pending []string
	for _, id := range slices.Sorted(maps.Keys(plan.Members)) {
		base := plugins[id]
		if base == nil {
			return plan, nil, fmt.Errorf("provider %q is not loaded", id)
		}
		mounted[id] = nil
		for _, name := range plan.Members[id] {
			p := newPlugin(base.file, base.dialect)
			p.home, p.profile = home, name
			if err := p.checkProfile(); err != nil {
				pending = append(pending, id+":"+name)
				continue
			}
			mounted[id] = append(mounted[id], p)
		}
	}
	if _, _, err := snapshot(plan.Owner, plan.Models, mounted); err != nil {
		return plan, nil, err
	}
	if b.preview != nil {
		err = json.MarshalWrite(b.preview, map[string]any{"models": plan.Models, "pools": plan.Members, "needs_login": pending, "revision": plan.Revision}, json.Deterministic(true))
		return plan, nil, err
	}
	plan, err = (poolapp.Commands{Store: b.st}).Start(ctx, key, plan)
	return plan, mounted, err
}
