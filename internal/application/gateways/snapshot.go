package gateways

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Schema is the newest snapshot schema this weir reads, and the one it
// publishes. Raise it with any change that an older gateway cannot read: a
// snapshot with a member it does not know fails there. Schema 1 has no
// version and no [Connections].
const Schema = 2

// UnreadableError reports online gateways that cannot read a release.
type UnreadableError struct {
	Schema int
	Nodes  []string
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("gateways %s cannot read release schema %d; upgrade or stop them first", strings.Join(e.Nodes, ", "), e.Schema)
}

// Snapshot versions forwarding rules. Never persist the live provider record,
// even with credentials omitted: URLs and headers can also contain secrets.
type Snapshot struct {
	Schema    int             `json:"schema,omitzero"`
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

// Decode reads a stored snapshot. It checks the schema first, so that a newer
// one is named as such and not by the first member that is unknown here.
func Decode(raw []byte) (Snapshot, error) {
	var head struct {
		Schema int `json:"schema"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return Snapshot{}, err
	}
	if head.Schema > Schema {
		return Snapshot{}, domain.Violation(fmt.Sprintf("its schema %d is newer than %d, the newest this weir reads; upgrade this weir", head.Schema, Schema))
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap, json.RejectUnknownMembers(true)); err != nil {
		return Snapshot{}, err
	}
	return snap, snap.Validate()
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
	pool, err := destination(p.ProxyAddress)
	if err != nil {
		return "", err
	}
	return digest([]any{p.Preset, p.Endpoints, p.Headers, p.Options, p.Proxy, p.ProxyID, pool})
}

func NewSnapshot(routes []routing.Route, providers []upstream.Provider) (Snapshot, error) {
	snap := Snapshot{Schema: Schema, Routes: routes}
	for _, p := range providers {
		b, err := binding(p)
		if err != nil {
			return Snapshot{}, err
		}
		snap.Providers = append(snap.Providers, Provider{p.ID, p.Name, b, p.Rewrite, p.Models, p.WebSearch})
	}
	return snap, nil
}

// Draft digests what an operator reviews. A provider's Binding stands for
// its connection.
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

// Resolve overlays what the release holds, its connections included, on the
// live providers, which keep their credentials and whether they are off. A
// provider deleted or recreated since publication is left out. So is one of a
// release without its connection that was redirected since. A rollback fails
// with [domain.ErrConflict] instead of publishing a target that is left out
// or has no credential for the address it goes back to.
func (s Snapshot) Resolve(live Live, connections Connections, rollback bool) ([]upstream.Provider, error) {
	byID := make(map[uuid.UUID]upstream.Provider, len(live.Providers))
	for _, p := range live.Providers {
		byID[p.ID] = p
	}
	providers := make([]upstream.Provider, 0, len(s.Providers))
	for _, v := range s.Providers {
		p, ok := byID[v.ID]
		stranded := false
		if c, published := connections[v.ID.String()]; ok && published {
			var err error
			if stranded, err = c.apply(&p, live); err != nil {
				return nil, err
			}
		} else if ok {
			b, err := binding(p)
			if err != nil {
				return nil, err
			}
			ok = b == v.Binding
		}
		if !ok || (p.ProxyID != nil && p.ProxyAddress == "") {
			if rollback {
				return nil, domain.ErrConflict
			}
			continue
		}
		if stranded && rollback {
			return nil, domain.ErrConflict
		}
		p.Name, p.Rewrite, p.Models, p.WebSearch = v.Name, v.Rewrite, v.Models, v.WebSearch
		providers = append(providers, p)
	}
	return providers, nil
}
