package persistence

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"strings"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func (s *Store) gatewayDraft(ctx context.Context) (gateways.Snapshot, error) {
	routes, err := s.Routes(ctx)
	if err != nil {
		return gateways.Snapshot{}, err
	}
	rows, err := s.db.List[providerPO](ctx, "SELECT * FROM providers ORDER BY lower(name)")
	if err != nil {
		return gateways.Snapshot{}, err
	}
	providers := mapRows(rows, providerPO.domain)
	// Bind the proxy destination without opening proxy credentials.
	type proxy struct {
		ID  uuid.UUID `db:"id"`
		URL string    `db:"url"`
	}
	proxies, err := s.db.List[proxy](ctx, "SELECT id,url FROM proxies")
	if err != nil {
		return gateways.Snapshot{}, err
	}
	addresses := make(map[uuid.UUID]string, len(proxies))
	for _, p := range proxies {
		addresses[p.ID] = p.URL
	}
	for i, p := range providers {
		if p.ProxyID != nil {
			providers[i].ProxyAddress = addresses[*p.ProxyID]
		}
	}
	return gateways.NewSnapshot(routes, providers)
}

func (s *Store) gatewayRevision(ctx context.Context) (int64, error) {
	type row struct {
		Revision int64 `db:"revision"`
	}
	r, err := s.db.Get[row](ctx, "SELECT coalesce(max(revision),0) AS revision FROM gateway_releases")
	return r.Revision, err
}

func (s *Store) gatewaySnapshot(ctx context.Context, revision int64) (gateways.Snapshot, error) {
	var snap gateways.Snapshot
	if revision == 0 {
		return snap, nil
	}
	type row struct {
		Snapshot []byte `db:"snapshot"`
	}
	r, err := s.db.Get[row](ctx, "SELECT snapshot FROM gateway_releases WHERE revision=@revision", cask.Args{"revision": revision})
	if err != nil {
		return snap, mapErr(err)
	}
	if err := json.Unmarshal(r.Snapshot, &snap, json.RejectUnknownMembers(true)); err != nil {
		return snap, err
	}
	return snap, snap.Validate()
}

// Gateways reads the draft, releases and node acknowledgements at one point
// in time. No credentials need be opened to review a change.
func (s *Store) Gateways(ctx context.Context) (out gateways.Status, err error) {
	err = s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		draft, err := s.gatewayDraft(ctx)
		if err != nil {
			return err
		}
		if out.Draft, err = draft.Draft(); err != nil {
			return err
		}
		if out.Releases, err = s.db.List[gateways.Release](ctx, `SELECT revision,source,created_at,routes,providers FROM gateway_releases ORDER BY revision DESC LIMIT 50`); err != nil {
			return err
		}
		if len(out.Releases) > 0 {
			out.Revision = out.Releases[0].Revision
		}
		published, err := s.gatewaySnapshot(ctx, out.Revision)
		if err != nil {
			return err
		}
		if out.Changes, err = draft.Changes(published); err != nil {
			return err
		}
		out.Nodes, err = s.db.List[gateways.Node](ctx, `SELECT id,version,revision,draining,applied_drain,inflight,requests,seen_at,error,
 owner IS NOT NULL AND seen_at > now()-interval '15 seconds' AS online
 FROM gateway_nodes WHERE seen_at > now()-interval '1 day' ORDER BY seen_at DESC,id`)
		return err
	})
	return
}

// ReleaseGateway runs inside the change and audit transaction. Serialize
// writers even before revision one exists, then fence edits while comparing
// the operator's draft and copying the exact reviewed document.
func (s *Store) ReleaseGateway(ctx context.Context, revision, source int64, draft string) error {
	if _, err := s.db.Exec(ctx, "LOCK TABLE gateway_releases IN EXCLUSIVE MODE"); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, "LOCK TABLE providers, routes, proxies IN SHARE MODE"); err != nil {
		return err
	}
	current, err := s.gatewayRevision(ctx)
	if err != nil {
		return err
	}
	if current != revision {
		return domain.ErrConflict
	}
	var snap gateways.Snapshot
	if source == 0 {
		snap, err = s.gatewayDraft(ctx)
		if err != nil {
			return err
		}
		hash, err := snap.Draft()
		if err != nil {
			return err
		}
		if hash != draft {
			return domain.ErrConflict
		}
		if err := snap.Validate(); err != nil {
			return err
		}
	} else {
		snap, err = s.gatewaySnapshot(ctx, source)
		if err != nil {
			return err
		}
		rows, err := s.db.List[providerPO](ctx, "SELECT * FROM providers")
		if err != nil {
			return err
		}
		providers := mapRows(rows, providerPO.domain)
		if err := s.withProxies(ctx, providers); err != nil {
			return err
		}
		if _, err = snap.Resolve(providers, true); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(snap, json.Deterministic(true))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO gateway_releases(revision,source,routes,providers,snapshot)
 VALUES(@revision,@source,@routes,@providers,@snapshot)`, cask.Args{"revision": current + 1, "source": source, "routes": len(snap.Routes), "providers": len(snap.Providers), "snapshot": raw})
	return mapErr(err)
}

// PublishedGateway obtains the release and its live credential bindings from
// one database snapshot. The current content policy follows a route across
// publishes and rollbacks, including a replacement using its old name.
func (s *Store) PublishedGateway(ctx context.Context) (revision int64, routes []routing.Route, providers []upstream.Provider, err error) {
	err = s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		var err error
		revision, err = s.gatewayRevision(ctx)
		if err != nil || revision == 0 {
			return err
		}
		snap, err := s.gatewaySnapshot(ctx, revision)
		if err != nil {
			return err
		}
		live, err := s.Providers(ctx)
		if err != nil {
			return err
		}
		providers, err = snap.Resolve(live, false)
		if err != nil {
			return err
		}
		current, err := s.Routes(ctx)
		if err != nil {
			return err
		}
		byID := make(map[uuid.UUID]*uuid.UUID, len(current))
		byName := make(map[string]*uuid.UUID, len(current))
		for _, r := range current {
			byID[r.ID] = r.SafetyPolicy
			byName[strings.ToLower(r.Name)] = r.SafetyPolicy
		}
		routes = snap.Routes
		for i, r := range routes {
			if policy, ok := byID[r.ID]; ok {
				routes[i].SafetyPolicy = policy
			} else if policy, ok := byName[strings.ToLower(r.Name)]; ok {
				routes[i].SafetyPolicy = policy
			}
		}
		return nil
	})
	return
}

// Heartbeat never overwrites the operator's desired drain state. Report
// applied_drain separately so a lost response cannot appear acknowledged.
func (s *Store) Heartbeat(ctx context.Context, owner string, n gateways.Node) (bool, error) {
	type row struct {
		Draining bool `db:"draining"`
	}
	r, err := s.db.Get[row](ctx, `INSERT INTO gateway_nodes(id,owner,version,revision,applied_drain,inflight,requests,error)
 VALUES(@id,@owner,@version,@revision,@applied,@inflight,@requests,@error)
 ON CONFLICT(id) DO UPDATE SET owner=excluded.owner,version=excluded.version,revision=excluded.revision,
 applied_drain=excluded.applied_drain,inflight=excluded.inflight,requests=excluded.requests,
 error=excluded.error,seen_at=excluded.seen_at
 WHERE gateway_nodes.owner IS NULL OR gateway_nodes.owner=excluded.owner
 OR gateway_nodes.seen_at<=clock_timestamp()-interval '15 seconds'
 RETURNING draining`, cask.Args{"id": n.ID, "owner": owner, "version": n.Version, "revision": n.Revision, "applied": n.AppliedDrain, "inflight": n.Inflight, "requests": n.Requests, "error": n.Error})
	if errors.Is(err, cask.ErrNotFound) {
		return false, domain.ErrConflict
	}
	return r.Draining, err
}

// LeaveGateway releases only this incarnation. The desired drain survives
// shutdown, including an arbitrarily long absence from the pool.
func (s *Store) LeaveGateway(ctx context.Context, id, owner string) error {
	_, err := s.db.Exec(ctx, "UPDATE gateway_nodes SET owner=NULL WHERE id=@id AND owner=@owner", cask.Args{"id": id, "owner": owner})
	return err
}

func (s *Store) DrainGateway(ctx context.Context, id string, draining bool) error {
	res, err := s.db.Exec(ctx, `UPDATE gateway_nodes SET draining=@draining WHERE id=@id AND owner IS NOT NULL AND seen_at>now()-interval '15 seconds'`, cask.Args{"id": id, "draining": draining})
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return domain.ErrNotFound
	}
	return err
}

func (s *Store) SweepGateways(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "DELETE FROM gateway_nodes WHERE NOT draining AND seen_at < now()-interval '7 days'")
	return err
}
