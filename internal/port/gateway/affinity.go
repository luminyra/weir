package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
)

const (
	// defaultCacheTTL is how long a prompt cache stays warm after a
	// request uses it, unless the request asks for an hour.
	defaultCacheTTL = 5 * time.Minute
	// longCacheTTL is the warm time of a request that marks a cache
	// breakpoint with a ttl of 1h.
	longCacheTTL = time.Hour
)

// AffinityStore shares which target last served each session of an
// auto sticky route with other instances.
type AffinityStore = inference.AffinityStore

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
	switch inference.Stickiness(rt) {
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
		return stick{key: inference.AffinityKey(rt.Name, seed), ttl: ttl}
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
