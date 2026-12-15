package inference

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
)

const (
	// defaultMaxSessions bounds the sessions remembered per instance.
	defaultMaxSessions = 100_000
	// affinitySaveEvery is how often, at most, a session that stays on its
	// target is written to the shared store.
	affinitySaveEvery = 30 * time.Second
	// affinityTimeout bounds a read or write of the shared store.
	affinityTimeout = 2 * time.Second
)

// Affinity remembers, per session of an auto sticky route, the candidate
// that last served it and until when its prompt cache is likely warm.
type Affinity struct {
	mu     sync.Mutex
	m      map[string]warm
	recent list.List
	max    int
	share  AffinityStore
	log    *slog.Logger
}

type warm struct {
	element *list.Element
	target  string // the candidate's id
	until   time.Time
	saved   time.Time // when the shared store last heard of it
}

func newAffinity(max int, share AffinityStore, log *slog.Logger) *Affinity {
	if max <= 0 {
		max = defaultMaxSessions
	}
	return &Affinity{m: map[string]warm{}, max: max, share: share, log: log}
}

// AffinityKey names a session of a route: a hash, so neither the key's
// ID nor the client's session is stored.
func AffinityKey(route, seed string) string {
	sum := sha256.Sum256([]byte(route + "\x00" + seed))
	return hex.EncodeToString(sum[:16])
}

// Get returns the candidate whose cache is warm for key at now, from
// memory or else the shared store.
func (a *Affinity) Get(ctx context.Context, key string, now time.Time) string {
	a.mu.Lock()
	w, ok := a.m[key]
	if ok && !w.until.After(now) {
		a.recent.Remove(w.element)
		delete(a.m, key)
		ok = false
	} else if ok {
		a.recent.MoveToFront(w.element)
	}
	a.mu.Unlock()
	if ok {
		return w.target
	}
	if a.share == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), affinityTimeout)
	defer cancel()
	target, until, found, err := a.share.Affinity(ctx, key)
	if err != nil {
		a.log.WarnContext(ctx, "cannot read a session's target", slog.Any("error", err))
		return ""
	}
	if !found || !until.After(now) {
		return ""
	}
	a.mu.Lock()
	a.put(key, warm{target: target, until: until, saved: now})
	a.mu.Unlock()
	return target
}

// Set records that target served the session under key at now, warm for
// ttl, and tells the shared store when it has not heard lately.
func (a *Affinity) Set(ctx context.Context, key, target string, now time.Time, ttl time.Duration) {
	until := now.Add(ttl)
	a.mu.Lock()
	prev, ok := a.m[key]
	if ok && prev.target == target && prev.until.After(until) {
		until = prev.until // a longer cache written earlier is still warm
	}
	w := warm{target: target, until: until, saved: prev.saved}
	save := a.share != nil && (!ok || prev.target != target || now.Sub(prev.saved) >= affinitySaveEvery)
	if save {
		w.saved = now
	}
	a.put(key, w)
	a.mu.Unlock()
	if !save {
		return
	}
	Background(ctx, affinityTimeout, func(ctx context.Context) {
		if err := a.share.SaveAffinity(ctx, key, target, until); err != nil {
			a.log.WarnContext(ctx, "cannot share a session's target", slog.Any("error", err))
		}
	})
}

// put stores w and evicts the least recently used session. a.mu is held.
func (a *Affinity) put(key string, w warm) {
	if prev, ok := a.m[key]; ok {
		w.element = prev.element
		a.recent.MoveToFront(w.element)
	} else {
		if len(a.m) >= a.max {
			delete(a.m, a.recent.Remove(a.recent.Back()).(string))
		}
		w.element = a.recent.PushFront(key)
	}
	a.m[key] = w
}

// Len counts the sessions remembered.
func (a *Affinity) Len() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.m)
}

// Stickiness is how a route keeps sessions: an empty mode follows
// Sticky.
func Stickiness(rt *routing.Route) routing.Stickiness {
	switch {
	case rt.Stickiness != "":
		return rt.Stickiness
	case rt.Sticky:
		return routing.StickyAuto
	}
	return routing.StickyOff
}
