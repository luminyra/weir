package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
)

const (
	// defaultCacheTTL is how long a prompt cache stays warm after a
	// request uses it, unless the request asks for an hour.
	defaultCacheTTL = 5 * time.Minute
	// longCacheTTL is the warm time of a request that marks a cache
	// breakpoint with a ttl of 1h.
	longCacheTTL = time.Hour
	// defaultMaxSessions bounds the sessions remembered per instance.
	defaultMaxSessions = 100_000
	// affinitySaveEvery is how often, at most, a session that stays on its
	// target is written to the shared store.
	affinitySaveEvery = 30 * time.Second
	// affinityTimeout bounds a read or write of the shared store.
	affinityTimeout = 2 * time.Second
)

// AffinityStore shares which target last served each session of an
// auto sticky route with other instances.
type AffinityStore interface {
	SaveAffinity(ctx context.Context, key, target string, until time.Time) error
	Affinity(ctx context.Context, key string) (target string, until time.Time, ok bool, err error)
}

// affinity remembers, per session of an auto sticky route, the candidate
// that last served it and until when its prompt cache is likely warm.
type affinity struct {
	mu    sync.Mutex
	m     map[string]warm
	max   int
	share AffinityStore
	log   *slog.Logger
}

type warm struct {
	target string // the candidate's id
	until  time.Time
	saved  time.Time // when the shared store last heard of it
}

func newAffinity(max int, share AffinityStore, log *slog.Logger) *affinity {
	if max <= 0 {
		max = defaultMaxSessions
	}
	return &affinity{m: map[string]warm{}, max: max, share: share, log: log}
}

// affinityKey names a session of a route: a hash, so neither the key's
// ID nor the client's session is stored.
func affinityKey(route, seed string) string {
	sum := sha256.Sum256([]byte(route + "\x00" + seed))
	return hex.EncodeToString(sum[:16])
}

// get returns the candidate whose cache is warm for key at now, from
// memory or else the shared store.
func (a *affinity) get(ctx context.Context, key string, now time.Time) string {
	a.mu.Lock()
	w, ok := a.m[key]
	if ok && !w.until.After(now) {
		delete(a.m, key)
		ok = false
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
	a.put(key, warm{target: target, until: until, saved: now}, now)
	a.mu.Unlock()
	return target
}

// set records that target served the session under key at now, warm for
// ttl, and tells the shared store when it has not heard lately.
func (a *affinity) set(ctx context.Context, key, target string, now time.Time, ttl time.Duration) {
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
	a.put(key, w, now)
	a.mu.Unlock()
	if !save {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), affinityTimeout)
		defer cancel()
		if err := a.share.SaveAffinity(ctx, key, target, until); err != nil {
			a.log.WarnContext(ctx, "cannot share a session's target", slog.Any("error", err))
		}
	}()
}

// put stores w under key, making room when the map is full: first by
// dropping what went cold, then any entry. a.mu is held.
func (a *affinity) put(key string, w warm, now time.Time) {
	if _, ok := a.m[key]; !ok && len(a.m) >= a.max {
		for k, v := range a.m {
			if !v.until.After(now) {
				delete(a.m, k)
			}
		}
		for k := range a.m {
			if len(a.m) < a.max {
				break
			}
			delete(a.m, k)
		}
	}
	a.m[key] = w
}

func (a *affinity) len() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.m)
}

// stickiness is how a route keeps sessions: an empty mode follows
// Sticky.
func stickiness(rt *routing.Route) routing.Stickiness {
	switch {
	case rt.Stickiness != "":
		return rt.Stickiness
	case rt.Sticky:
		return routing.StickyAuto
	}
	return routing.StickyOff
}

// stick is what a request's route does with its session.
type stick struct {
	seed string // rendezvous seed for StickySession
	key  string // affinity key for StickyAuto
	ttl  time.Duration
}

// sticky works out how the request keeps its session on rt; cache says
// whether the request can warm a prompt cache, which only chat can.
func (g *Gateway) sticky(rt *routing.Route, p *Principal, r *http.Request, body []byte, cache bool) stick {
	seed := p.Key.ID + "|" + session(r)
	switch stickiness(rt) {
	case routing.StickySession:
		return stick{seed: seed}
	case routing.StickyAuto:
		if !cache {
			return stick{}
		}
		ttl := g.o.CacheTTL
		if longCache(body) {
			ttl = max(ttl, longCacheTTL)
		}
		return stick{key: affinityKey(rt.Name, seed), ttl: ttl}
	}
	return stick{}
}

// longCache reports whether a request body marks a cache breakpoint
// with "cache_control": {"ttl": "1h"}.
func longCache(body []byte) bool {
	if !bytes.Contains(body, []byte(`"1h"`)) {
		return false
	}
	dec := jsontext.NewDecoder(bytes.NewReader(body))
	for {
		tok, err := dec.ReadToken()
		if err != nil {
			return false
		}
		if tok.Kind() == '"' && tok.String() == "1h" && strings.HasSuffix(string(dec.StackPointer()), "/cache_control/ttl") {
			return true
		}
	}
}
