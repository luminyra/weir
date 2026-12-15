// Package pool models ordered membership of private subscription pools.
// An empty provider entry deliberately has no eligible accounts.
package pool

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/domain/upstream"
)

type Selection map[string][]string

var profile = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func (s Selection) With(provider, name string, add bool) (Selection, error) {
	names, ok := s[provider]
	if !ok || !profile.MatchString(name) {
		return nil, errors.New("unknown provider or invalid profile")
	}
	i := slices.Index(names, name)
	out := maps.Clone(s)
	if add && i < 0 {
		out[provider] = append(slices.Clone(names), name)
	}
	if !add && i >= 0 {
		out[provider] = slices.Delete(slices.Clone(names), i, i+1)
	}
	return out, nil
}

func (s Selection) Validate(models []string) error {
	providers := map[string]bool{}
	for _, spec := range models {
		_, ref, ok := strings.Cut(spec, "=")
		provider, _, found := strings.Cut(ref, "/")
		if !ok || !found || provider == "" {
			return errors.New("expected alias=provider/model")
		}
		providers[provider] = true
	}
	if len(providers) == 0 || len(providers) != len(s) {
		return errors.New("each provider needs a pool and a model")
	}
	for id, names := range s {
		if !providers[id] {
			return errors.New("pool provider has no configured model")
		}
		seen := map[string]bool{}
		for _, name := range names {
			if !profile.MatchString(name) || seen[name] {
				return errors.New("invalid or duplicate profile")
			}
			seen[name] = true
		}
	}
	return nil
}

type Window struct {
	upstream.QuotaWindow
	Model     string  `json:"model,omitempty"`
	Remaining float64 `json:"remaining"`
}
type Reading struct {
	Account     string     `json:"account"`
	Plan        string     `json:"plan,omitempty"`
	Windows     []Window   `json:"windows,omitempty"`
	ReadAt      *time.Time `json:"read_at,omitzero"`
	Error       string     `json:"error,omitempty"`
	Unsupported bool       `json:"unsupported,omitzero"`
}
