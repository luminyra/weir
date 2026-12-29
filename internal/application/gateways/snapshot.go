package gateways

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"net/url"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Snapshot versions forwarding rules. Never persist the live provider record,
// even with credentials omitted: URLs and headers can also contain secrets.
type Snapshot struct {
	Routes    []routing.Route `json:"routes"`
	Providers []Provider      `json:"providers"`
}

type Provider struct {
	ID        uuid.UUID           `json:"id"`
	Name      string              `json:"name"`
	Binding   string              `json:"binding"`
	Rewrite   []rewrite.Rule      `json:"rewrite,omitempty"`
	Models    []string            `json:"models,omitempty"`
	WebSearch *upstream.WebSearch `json:"web_search,omitempty"`
}

type Changes struct {
	Routes    []string `json:"routes"`
	Providers []string `json:"providers"`
}

func digest(v any) (string, error) {
	raw, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:]), nil
}

func binding(p upstream.Provider) (string, error) {
	var destination string
	if p.ProxyAddress != "" {
		u, err := url.Parse(p.ProxyAddress)
		if err != nil {
			return "", domain.Invalid("proxy", "invalid address")
		}
		u.User = nil
		destination = u.String()
	}
	return digest([]any{p.Preset, p.Endpoints, p.Headers, p.Options, p.Proxy, p.ProxyID, destination})
}

func NewSnapshot(routes []routing.Route, providers []upstream.Provider) (Snapshot, error) {
	snap := Snapshot{Routes: routes}
	for _, p := range providers {
		b, err := binding(p)
		if err != nil {
			return Snapshot{}, err
		}
		snap.Providers = append(snap.Providers, Provider{p.ID, p.Name, b, p.Rewrite, p.Models, p.WebSearch})
	}
	return snap, nil
}

func (s Snapshot) Draft() (string, error) { return digest(s) }

func (s Snapshot) Validate() error {
	routes := make(map[string]*routing.Route, len(s.Routes))
	for i := range s.Routes {
		routes[strings.ToLower(s.Routes[i].Name)] = &s.Routes[i]
	}
	providers := make(map[string]bool, len(s.Providers))
	for _, p := range s.Providers {
		providers[strings.ToLower(p.Name)] = true
	}
	for _, r := range s.Routes {
		if err := r.Validate(); err != nil {
			return err
		}
		if err := routing.Nesting(&r, routes); err != nil {
			return err
		}
		for _, t := range r.Targets {
			if t.Route == "" && !providers[strings.ToLower(t.Provider)] {
				return domain.Invalid("targets", "missing provider for "+r.Name)
			}
		}
	}
	return nil
}

func changed[T any](a, b []T, key func(T) string) ([]string, error) {
	hashes := make(map[string]string, len(a))
	for _, v := range a {
		h, err := digest(v)
		if err != nil {
			return nil, err
		}
		hashes[key(v)] = h
	}
	for _, v := range b {
		h, err := digest(v)
		if err != nil {
			return nil, err
		}
		name := key(v)
		if hashes[name] == h {
			delete(hashes, name)
		} else {
			hashes[name] = h
		}
	}
	names := make([]string, 0, len(hashes))
	for name := range hashes {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

func (s Snapshot) Changes(previous Snapshot) (Changes, error) {
	routes, err := changed(s.Routes, previous.Routes, func(r routing.Route) string { return r.Name })
	if err != nil {
		return Changes{}, err
	}
	providers, err := changed(s.Providers, previous.Providers, func(p Provider) string { return p.Name })
	return Changes{routes, providers}, err
}

// Resolve overlays only versioned fields on the live credential pool. A
// provider deleted, recreated or redirected since publication cannot forward
// with the old snapshot. Reject rollback rather than publish a partial target.
func (s Snapshot) Resolve(live []upstream.Provider, rollback bool) ([]upstream.Provider, error) {
	byID := make(map[uuid.UUID]upstream.Provider, len(live))
	for _, p := range live {
		byID[p.ID] = p
	}
	providers := make([]upstream.Provider, 0, len(s.Providers))
	for _, v := range s.Providers {
		p, ok := byID[v.ID]
		b, err := binding(p)
		if err != nil {
			return nil, err
		}
		if !ok || b != v.Binding || (p.ProxyID != nil && p.ProxyAddress == "") {
			if rollback {
				return nil, domain.ErrConflict
			}
			continue
		}
		p.Name, p.Rewrite, p.Models, p.WebSearch = v.Name, v.Rewrite, v.Models, v.WebSearch
		providers = append(providers, p)
	}
	return providers, nil
}
