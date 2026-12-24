package gateway

import (
	"cmp"
	"context"
	"sync"
	"time"
	"uuid"
)

// defaultLingerLimit is Options.LingerLimit unless set.
const defaultLingerLimit = 100

// lingering counts the answers read on without their client.
type lingering struct {
	mu   sync.Mutex
	apps map[uuid.UUID]int
	// stopped is closed when weir shuts down.
	stopped chan struct{}
	stop    sync.Once
}

func newLingering() *lingering {
	return &lingering{apps: map[uuid.UUID]int{}, stopped: make(chan struct{})}
}

// take counts one more answer of an application, unless it has limit.
func (l *lingering) take(app uuid.UUID, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.apps[app] >= limit {
		return false
	}
	l.apps[app]++
	return true
}

func (l *lingering) free(app uuid.UUID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.apps[app]--; l.apps[app] <= 0 {
		delete(l.apps, app)
	}
}

// StopLingering ends the answers read on without their client, now and
// from now on, so that they do not hold up a shutdown.
func (g *Gateway) StopLingering() { g.linger.stop.Do(func() { close(g.linger.stopped) }) }

// linger lets a request of an application that charges for its usage go on
// for a while without its client, to learn what the provider bills: a
// client could else leave just before the end and pay for a guess. The
// request keeps the slots it holds until done, so that leaving frees none
// sooner than staying.
func (x *exchange) linger() (done func()) {
	g, app := x.g, x.call.Caller.Application
	if !x.call.Durable(g.o.Ledger) || g.o.LingerTimeout <= 0 {
		return func() {}
	}
	x.client = x.r.Context()
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(x.client))
	x.r = x.r.WithContext(ctx)
	unwatch := context.AfterFunc(x.client, func() {
		defer cancel(context.Cause(x.client))
		s := x.current.Load()
		if s == nil || !s.sent.Load() || !g.linger.take(app.ID, cmp.Or(g.o.LingerLimit, defaultLingerLimit)) {
			return
		}
		defer g.linger.free(app.ID)
		timer := time.NewTimer(g.o.LingerTimeout)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-g.linger.stopped:
		case <-ctx.Done():
		}
	})
	return func() {
		unwatch()
		cancel(nil)
	}
}

// left reports a request that goes on without its client.
func (x *exchange) left() bool { return x.client != nil && x.client.Err() != nil }
