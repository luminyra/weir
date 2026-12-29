package weir

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/domain"
)

// gatewayNode is local to a process. An unavailable database cannot leave a
// partitioned gateway admitting requests indefinitely with stale permissions.
type gatewayNode struct {
	id, owner, version           string
	revision, requests, inflight atomic.Int64
	failed, degraded, draining   atomic.Bool
	seen                         atomic.Pointer[time.Time]
}

func (n *gatewayNode) ready(context.Context) error {
	switch last := n.seen.Load(); {
	case last == nil || time.Since(*last) >= 15*time.Second:
		return errors.New("gateway heartbeat expired")
	case n.draining.Load():
		return errors.New("gateway draining")
	case n.revision.Load() == 0:
		return errors.New("awaiting first gateway release")
	case n.failed.Load():
		return errors.New("gateway reload failed")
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
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	lastContact := time.Now()
	for {
		now := time.Now()
		pulse, cancel := context.WithTimeout(ctx, 2*time.Second)
		draining, err := a.store.Heartbeat(pulse, n.owner, gateways.Node{ID: n.id, Version: n.version, Revision: n.revision.Load(),
			Inflight: n.inflight.Load(), Requests: n.requests.Load(), AppliedDrain: n.draining.Load(), Error: n.failed.Load() || n.degraded.Load()})
		cancel()
		if err == nil {
			n.draining.Store(draining)
			// Never reopen on a stale release after losing contact. The
			// notification listener might not have reconnected yet.
			if time.Since(lastContact) >= 15*time.Second {
				refresh, stop := context.WithTimeout(ctx, 15*time.Second)
				err = a.reload(refresh)
				stop()
			}
			if err == nil {
				lastContact = now
				n.seen.Store(&now)
			}
		} else if ctx.Err() == nil {
			if errors.Is(err, domain.ErrConflict) {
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
