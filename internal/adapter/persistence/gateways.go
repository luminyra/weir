package persistence

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// gatewayDraft returns the live routes and providers as a snapshot, and the
// providers, without credentials.
func (s *Store) gatewayDraft(ctx context.Context) (gateways.Snapshot, []upstream.Provider, error) {
	routes, err := s.Routes(ctx)
	if err != nil {
		return gateways.Snapshot{}, nil, err
	}
	rows, err := s.db.List[providerPO](ctx, "SELECT * FROM providers ORDER BY lower(name)")
	if err != nil {
		return gateways.Snapshot{}, nil, err
	}
	providers := mapRows(rows, providerPO.domain)
	// Bind the proxy destination without opening proxy credentials.
	type proxy struct {
		ID  uuid.UUID `db:"id"`
		URL string    `db:"url"`
	}
	proxies, err := s.db.List[proxy](ctx, "SELECT id,url FROM proxies")
	if err != nil {
		return gateways.Snapshot{}, nil, err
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
	snap, err := gateways.NewSnapshot(routes, providers)
	return snap, providers, err
}

func (s *Store) gatewayRevision(ctx context.Context) (int64, error) {
	type row struct {
		Revision int64 `db:"revision"`
	}
	r, err := s.db.Get[row](ctx, "SELECT coalesce(max(revision),0) AS revision FROM gateway_releases")
	return r.Revision, err
}

// release is a stored release: its snapshot, and its connections, sealed.
type release struct {
	gateways.Snapshot
	revision    int64
	connections string
}

func (s *Store) gatewayRelease(ctx context.Context, revision int64) (release, error) {
	if revision == 0 {
		return release{}, nil
	}
	type row struct {
		Snapshot    []byte `db:"snapshot"`
		Connections string `db:"connections"`
	}
	r, err := s.db.Get[row](ctx, "SELECT snapshot,connections FROM gateway_releases WHERE revision=@revision", cask.Args{"revision": revision})
	if err != nil {
		return release{}, mapErr(err)
	}
	snap, err := gateways.Decode(r.Snapshot)
	if err != nil {
		return release{}, fmt.Errorf("gateway release %d: %w", revision, err)
	}
	return release{snap, revision, r.Connections}, nil
}

// releaseOwner binds sealed connections to their release.
func releaseOwner(revision int64) string { return "gateway_release:" + strconv.FormatInt(revision, 10) }

// sealConnections returns c sealed for a release, empty when it has none.
func (s *Store) sealConnections(revision int64, c gateways.Connections) (string, error) {
	if c == nil {
		return "", nil
	}
	raw, err := json.Marshal(c, json.Deterministic(true))
	return s.keys.SealString(string(raw), releaseOwner(revision)), err
}

// openConnections returns the connections of a release, nil for one that
// was made without them.
func (s *Store) openConnections(revision int64, sealed string) (gateways.Connections, error) {
	if sealed == "" {
		return nil, nil
	}
	raw, err := s.keys.OpenString(sealed, releaseOwner(revision))
	if err != nil {
		return nil, domain.Violation(fmt.Sprintf("the connections of gateway release %d do not decrypt; check secrets.key or publish again", revision))
	}
	var c gateways.Connections
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		// Without the cause, which may quote what was sealed.
		return nil, fmt.Errorf("the connections of gateway release %d are not readable", revision)
	}
	return c, nil
}

// resolveRelease returns the providers of a release as gateways reach them,
// and its connections.
func (s *Store) resolveRelease(ctx context.Context, r release, rollback bool) ([]upstream.Provider, gateways.Connections, error) {
	connections, err := s.openConnections(r.revision, r.connections)
	if err != nil {
		return nil, nil, err
	}
	var live gateways.Live
	if live.Providers, err = s.Providers(ctx); err != nil {
		return nil, nil, err
	}
	if connections != nil {
		if live.Proxies, err = s.Proxies(ctx); err != nil {
			return nil, nil, err
		}
		if live.Addresses, err = s.credentialAddresses(ctx); err != nil {
			return nil, nil, err
		}
	}
	providers, err := r.Resolve(live, connections, rollback)
	return providers, connections, err
}

// resealReleases seals again the connections sealed with an old key. It
// leaves those that do not open: nothing but that release needs them.
func (s *Store) resealReleases(ctx context.Context) (int, error) {
	type head struct {
		Revision int64  `db:"revision"`
		Header   string `db:"header"`
	}
	// The header names the key; the rest of each may be large.
	rows, err := s.db.List[head](ctx, `SELECT revision,split_part(connections,':',1)||':'||split_part(connections,':',2)||':' AS header
 FROM gateway_releases WHERE connections<>'' ORDER BY revision`)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if !s.keys.StaleString(r.Header) {
			continue
		}
		old, err := s.db.Get[string](ctx, "SELECT connections FROM gateway_releases WHERE revision=@revision", cask.Args{"revision": r.Revision})
		if err != nil {
			return n, mapErr(err)
		}
		connections, err := s.openConnections(r.Revision, old)
		if err != nil {
			slog.WarnContext(ctx, "gateway release not sealed with the current key", slog.Any("error", err))
			continue
		}
		sealed, err := s.sealConnections(r.Revision, connections)
		if err != nil {
			return n, err
		}
		if _, err := s.db.Exec(ctx, "UPDATE gateway_releases SET connections=@sealed WHERE revision=@revision AND connections=@old",
			cask.Args{"revision": r.Revision, "old": old, "sealed": sealed}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// reported selects what a node says of itself in the columns that an older
// weir leaves alone, with their defaults for one that did not write them.
const reported = `CASE WHEN owner IS NULL OR reported_by=owner THEN release_schema ELSE 1 END AS release_schema,
 CASE WHEN owner IS NULL OR reported_by=owner THEN reason ELSE '' END AS reason`

// readable fails while an online node cannot read a release schema.
func (s *Store) readable(ctx context.Context, schema int) error {
	type row struct {
		ID string `db:"id"`
	}
	nodes, err := s.db.List[row](ctx, `SELECT id FROM (SELECT id,`+reported+` FROM gateway_nodes
 WHERE owner IS NOT NULL AND seen_at > now()-interval '15 seconds') AS online WHERE release_schema < @schema ORDER BY id`, cask.Args{"schema": schema})
	if err != nil || len(nodes) == 0 {
		return err
	}
	return &gateways.UnreadableError{Schema: schema, Nodes: mapRows(nodes, func(r row) string { return r.ID })}
}

// Gateways reads the draft, releases and node acknowledgements at one point
// in time. No credentials need be opened to review a change.
func (s *Store) Gateways(ctx context.Context) (out gateways.Status, err error) {
	err = s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		draft, _, err := s.gatewayDraft(ctx)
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
		published, err := s.gatewayRelease(ctx, out.Revision)
		if err != nil {
			return err
		}
		if out.Changes, err = draft.Changes(published.Snapshot); err != nil {
			return err
		}
		out.Nodes, err = s.db.List[gateways.Node](ctx, `SELECT id,version,revision,draining,applied_drain,inflight,requests,seen_at,error,`+reported+`,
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
	var connections gateways.Connections
	if source == 0 {
		var providers []upstream.Provider
		if snap, providers, err = s.gatewayDraft(ctx); err != nil {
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
		if err := s.withProxies(ctx, providers); err != nil {
			return err
		}
		connections = gateways.NewConnections(providers)
		for _, p := range providers {
			if err := s.approveAddress(ctx, p); err != nil {
				return err
			}
		}
	} else {
		r, err := s.gatewayRelease(ctx, source)
		if err != nil {
			return err
		}
		if _, connections, err = s.resolveRelease(ctx, r, true); err != nil {
			return err
		}
		snap = r.Snapshot
	}
	if err := s.readable(ctx, snap.Schema); err != nil {
		return err
	}
	raw, err := json.Marshal(snap, json.Deterministic(true))
	if err != nil {
		return err
	}
	sealed, err := s.sealConnections(current+1, connections)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO gateway_releases(revision,source,routes,providers,snapshot,connections)
 VALUES(@revision,@source,@routes,@providers,@snapshot,@connections)`, cask.Args{"revision": current + 1, "source": source, "routes": len(snap.Routes), "providers": len(snap.Providers), "snapshot": raw, "connections": sealed})
	return mapErr(err)
}

// PublishedGateway obtains the release and its live credentials from
// one database snapshot. The current content policy follows a route across
// publishes and rollbacks, including a replacement using its old name.
func (s *Store) PublishedGateway(ctx context.Context) (revision int64, routes []routing.Route, providers []upstream.Provider, err error) {
	err = s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		var err error
		revision, err = s.gatewayRevision(ctx)
		if err != nil || revision == 0 {
			return err
		}
		r, err := s.gatewayRelease(ctx, revision)
		if err != nil {
			return err
		}
		if providers, _, err = s.resolveRelease(ctx, r, false); err != nil {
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
		routes = r.Routes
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
	r, err := s.db.Get[row](ctx, `INSERT INTO gateway_nodes(id,owner,version,revision,applied_drain,inflight,requests,error,reason,release_schema,reported_by)
 VALUES(@id,@owner,@version,@revision,@applied,@inflight,@requests,@error,@reason,@schema,@owner)
 ON CONFLICT(id) DO UPDATE SET owner=excluded.owner,version=excluded.version,revision=excluded.revision,
 applied_drain=excluded.applied_drain,inflight=excluded.inflight,requests=excluded.requests,
 error=excluded.error,reason=excluded.reason,release_schema=excluded.release_schema,reported_by=excluded.reported_by,seen_at=excluded.seen_at
 WHERE gateway_nodes.owner IS NULL OR gateway_nodes.owner=excluded.owner
 OR gateway_nodes.seen_at<=clock_timestamp()-interval '15 seconds'
 RETURNING draining`, cask.Args{"id": n.ID, "owner": owner, "version": n.Version, "revision": n.Revision, "applied": n.AppliedDrain, "inflight": n.Inflight, "requests": n.Requests, "error": n.Error, "reason": cleanText(n.Reason), "schema": n.ReleaseSchema})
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
