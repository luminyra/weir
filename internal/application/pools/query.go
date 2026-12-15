// Package pools coordinates private pool ownership, bootstrap and edits.
package pools

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/weir/internal/domain/pool"
)

type State struct {
	Owner    access.Member
	Models   []string
	Members  pool.Selection
	Revision int64
}

type Reader interface {
	PrivatePools(context.Context, access.Key) (State, error)
}

// Plan returns the stored selection or a validated seed for an empty workspace.
// Only explicitly supplied inputs are compared on subsequent starts.
func Plan(ctx context.Context, r Reader, key access.Key, models []string, seed pool.Selection) (State, error) {
	current, err := r.PrivatePools(ctx, key)
	if err != nil {
		return State{}, err
	}
	if current.Revision != 0 {
		if len(models) > 0 && !slices.Equal(current.Models, models) {
			return State{}, errors.New("model flags conflict with PostgreSQL, omit -model")
		}
		for id, names := range seed {
			if existing, ok := current.Members[id]; !ok || !slices.Equal(existing, names) {
				return State{}, errors.New("account selection conflicts with PostgreSQL, use weir auth add or remove")
			}
		}
		return current, current.Members.Validate(current.Models)
	}
	if len(models) == 0 {
		models = []string{"codex=codex/default", "claude=claude/sonnet"}
	}
	members := maps.Clone(seed)
	if members == nil {
		members = pool.Selection{}
	}
	for _, spec := range models {
		_, ref, _ := strings.Cut(spec, "=")
		id, _, _ := strings.Cut(ref, "/")
		if _, ok := members[id]; !ok {
			members[id] = []string{"default"}
		}
	}
	return State{Models: models, Members: members}, members.Validate(models)
}
