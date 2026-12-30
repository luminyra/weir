package weir

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luminyra/resil"

	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/domain"
)

// gatewayNode is local to a process. An unavailable database cannot leave a
// partitioned gateway admitting requests indefinitely with stale permissions.
type gatewayNode struct {
	id, owner, version           string
	revision, requests, inflight atomic.Int64 // revision is of the last good load
	draining                     atomic.Bool
	seen                         atomic.Pointer[time.Time]
	// stale says that the last reload failed and the one before it serves on;
	// degraded says why, or what the last good load leaves out, else nil.
	stale    atomic.Bool
	degraded atomic.Pointer[string]
	retry    chan struct{} // asks follow to reload again; holds one
	// lapses counts the times contact with the database was lost and found
	// again, and checked those that a reload has finished since. The node is
	// closed in between, as it may have missed a release.
	lapses, checked atomic.Int64
}

const (
	// contactTimeout closes a gateway that did not renew its lease. The
	// database lets another process take the lease after the same time.
	contactTimeout = 15 * time.Second
	// maxReason bounds the reason a gateway reports.
	maxReason = 500
)

// loaded notes a good load and what it leaves out.
func (n *gatewayNode) loaded(revision int64, problems []string) {
	n.revision.Store(revision)
	n.stale.Store(false)
	switch len(problems) {
	case 0:
		n.degraded.Store(nil)
	case 1:
		n.degrade(problems[0])
	default:
		n.degrade(fmt.Sprintf("%d configuration problems, such as %s", len(problems), problems[0]))
	}
}

// failed notes that a reload failed and has follow try again.
func (n *gatewayNode) failed(err error) {
	n.stale.Store(true)
	n.degrade("configuration not reloaded: " + err.Error())
	select {
	case n.retry <- struct{}{}:
	default:
	}
}

func (n *gatewayNode) degrade(reason string) {
	reason = reason[:min(len(reason), maxReason)]
	n.degraded.Store(&reason)
}

// status is what the node reports with its heartbeat.
func (n *gatewayNode) status() gateways.Node {
	out := gateways.Node{ID: n.id, Version: n.version, Revision: n.revision.Load(), ReleaseSchema: gateways.Schema,
		Inflight: n.inflight.Load(), Requests: n.requests.Load(), AppliedDrain: n.draining.Load()}
	if reason := n.degraded.Load(); reason != nil {
		out.Error, out.Reason = true, *reason
	}
	return out
}

// ready says why the node takes no requests. A failed reload is no reason
// once a release loaded: the last good one serves on, while each request
// still checks its key, member and application in the database.
func (n *gatewayNode) ready(context.Context) error {
	switch last := n.seen.Load(); {
	case last == nil || time.Since(*last) >= contactTimeout:
		return errors.New("gateway heartbeat expired")
	case n.draining.Load():
		return errors.New("gateway draining")
	case n.revision.Load() == 0:
		return errors.New("awaiting first gateway release")
	case n.checked.Load() != n.lapses.Load():
		return errors.New("gateway checking for changes after losing contact")
	}
	return nil
}

func (n *gatewayNode) admit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Count first: once a drain is acknowledged no admitted request
		// may still be about to increment the in-flight gauge.
		n.inflight.Add(1)
		defer n.inflight.Add(-1)
		if n.ready(r.Context()) != nil {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "gateway unavailable", http.StatusServiceUnavailable)
			return
		}
		n.requests.Add(1)
		next.ServeHTTP(w, r)
	})
}

func (a *runtime) heartbeat(ctx context.Context) error {
	n := a.node
	var checks sync.WaitGroup
	defer checks.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	lastContact := time.Now()
	for {
		now := time.Now()
		pulse, cancel := context.WithTimeout(ctx, 2*time.Second)
		draining, err := a.store.Heartbeat(pulse, n.owner, n.status())
		cancel()
		if err == nil {
			n.draining.Store(draining)
			// Look for what was missed before reopening: the notification
			// listener might not have reconnected yet. When that reload fails,
			// the node reopens on its last good release, degraded, as one that
			// never lost contact would be serving. Beats go on meanwhile, so
			// that a slow reload does not cost the lease.
			if time.Since(lastContact) >= contactTimeout {
				n.lapses.Add(1)
				checks.Go(func() { a.refresh(ctx) })
			}
			lastContact = now
			n.seen.Store(&now)
		} else if ctx.Err() == nil {
			if errors.Is(err, domain.ErrConflict) {
				n.seen.Store(nil) // closed at once, not when the process stops
				return errors.New("gateway.node_id already in use by another live gateway")
			}
			a.logger.WarnContext(ctx, "gateway heartbeat failed", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// follow reloads again, with backoff, after a reload failed, until one
// succeeds. Notifications and the refresh interval reload meanwhile too.
func (a *runtime) follow(ctx context.Context) error {
	n := a.node
	retry := resil.Retry{Delay: time.Second, MaxDelay: time.Minute, Jitter: 0.2}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-n.retry:
		}
		for attempt := 1; n.stale.Load() && retry.Wait(ctx, attempt); attempt++ {
			if n.stale.Load() {
				a.refresh(ctx)
			}
		}
	}
}
