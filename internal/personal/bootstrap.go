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

	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/pool"
)

// SeedSelection returns the initial selection of an empty workspace: the
// provider:profile refs, or the legacy pool file at path. The legacy
// selection is read only when explicitly requested. Never accept paths,
// login material or executable names from imported data.
func SeedSelection(refs []string, path string) (pool.Selection, error) {
	seed := pool.Selection{}
	if path != "" {
		if len(refs) > 0 {
			return nil, errors.New("choose either -account or -import-pool")
		}
		var err error
		if seed, err = readLegacyPool(path); err != nil {
			return nil, err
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

// readLegacyPool reads a pool file of the versions before the workspace,
// of at most 1 MiB.
func readLegacyPool(path string) (pool.Selection, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var seed pool.Selection
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &seed) != nil || seed == nil {
		return nil, errors.New("invalid legacy pool")
	}
	for id, names := range seed {
		if id == "" || strings.ContainsAny(id, ":/\\") || names == nil {
			return nil, errors.New("invalid legacy pool entry")
		}
	}
	return seed, nil
}

// plan reads the stored pool, or plans a first one from the seed, and
// mounts a worker on each of its profiles that has a login; the others
// are pending. It saves nothing.
func (s Setup) plan(ctx context.Context, key access.Key, w *workers) (poolapp.State, map[string][]*plugin, []string, error) {
	plan, err := poolapp.Plan(ctx, s.Store, key, s.Models, s.Seed)
	if err != nil {
		return plan, nil, nil, err
	}
	mounted := map[string][]*plugin{}
	var pending []string
	for _, id := range slices.Sorted(maps.Keys(plan.Members)) {
		if s.Plugins[id] == nil {
			return plan, nil, nil, fmt.Errorf("provider %q is not loaded", id)
		}
		mounted[id] = nil
		for _, name := range plan.Members[id] {
			p := w.get(id, name)
			if err := p.checkProfile(); err != nil {
				pending = append(pending, id+":"+name)
				continue
			}
			mounted[id] = append(mounted[id], p)
		}
	}
	if _, _, err := snapshot(s.Wire, plan.Owner, plan.Models, mounted); err != nil {
		return plan, nil, nil, err
	}
	return plan, mounted, pending, nil
}
