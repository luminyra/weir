package gateway

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/luminyra/resil"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/usage"
)

// tokenWindow is the window of a key's tokens per minute.
const tokenWindow = time.Minute

// tokenLimits counts each key's tokens per minute in a counter store, so
// that every instance sees them: a request is admitted while the tokens
// the key used in the last minute, a sliding window weighed from two
// fixed ones, are under its limit, and the tokens it used are counted when
// it ends. Requests in flight are not counted, so a key may go over its
// limit by what they use.
type tokenLimits struct {
	store resil.CounterStore

	mu sync.Mutex
	// prev holds each key's count of the window before the current one,
	// which no longer grows but by requests that end late.
	prev map[string]windowCount
}

type windowCount struct {
	window, count int64
}

// maxPrevKeys bounds the previous windows kept; past it they are read
// again.
const maxPrevKeys = 100000

func newTokenLimits(store resil.CounterStore) *tokenLimits {
	if store == nil {
		store = resil.NewMemoryCounterStore()
	}
	return &tokenLimits{store: store, prev: map[string]windowCount{}}
}

// tpm is a key's tokens per minute, zero for none.
func (g *Gateway) tpm(k *access.Key) int {
	if k.TPM > 0 {
		return k.TPM
	}
	return max(g.o.DefaultTPM, 0)
}

func counterKey(id string, window int64) string {
	return "weir_tpm:" + id + ":" + strconv.FormatInt(window, 10)
}

// admitTokens reports whether a key is under its tokens per minute, or
// else how long until it is. A store that does not answer admits the
// request.
func (g *Gateway) admitTokens(ctx context.Context, k *access.Key) (bool, time.Duration) {
	limit := g.tpm(k)
	if limit == 0 {
		return true, 0
	}
	now := g.o.now()
	window := now.Unix() / int64(tokenWindow/time.Second)
	cur, err := g.tokens.store.Load(ctx, counterKey(k.ID, window))
	if err != nil {
		g.warnLimiter(err)
		return true, 0
	}
	prev, err := g.tokens.previous(ctx, k.ID, window-1)
	if err != nil {
		g.warnLimiter(err)
		return true, 0
	}
	elapsed := now.Sub(time.Unix(window*int64(tokenWindow/time.Second), 0))
	ok, wait := tokenRoom(limit, cur, prev, elapsed)
	return ok, wait
}

// tokenRoom decides on a sliding window weighed from the current fixed
// window's count cur, elapsed into it, and the previous one's prev: the
// key has room while cur + prev × (1 − elapsed/window) is under limit;
// else it says when it will.
func tokenRoom(limit int, cur, prev int64, elapsed time.Duration) (bool, time.Duration) {
	w := float64(tokenWindow)
	used := float64(cur) + float64(prev)*(1-float64(elapsed)/w)
	l := float64(limit)
	if used < l {
		return true, 0
	}
	var wait time.Duration
	if float64(cur) < l {
		// The previous window's weight must fall until it fits.
		wait = time.Duration(w*(1-(l-float64(cur))/float64(prev))) - elapsed
	} else {
		// Next window, this one is the previous: its weight must fall.
		wait = tokenWindow - elapsed + time.Duration(w*(1-l/float64(cur)))
	}
	return false, min(max(wait, time.Second), 2*tokenWindow)
}

// previous returns a key's count of an ended window, read once.
func (t *tokenLimits) previous(ctx context.Context, id string, window int64) (int64, error) {
	t.mu.Lock()
	c, ok := t.prev[id]
	t.mu.Unlock()
	if ok && c.window == window {
		return c.count, nil
	}
	n, err := t.store.Load(ctx, counterKey(id, window))
	if err != nil {
		return 0, err
	}
	t.mu.Lock()
	if len(t.prev) >= maxPrevKeys {
		clear(t.prev)
	}
	t.prev[id] = windowCount{window, n}
	t.mu.Unlock()
	return n, nil
}

// limitedTokens are the tokens a request counts against its key's tokens
// per minute: uncached input, cache writes, output, audio and image tokens. Cache reads count
// as they do in Anthropic's input limits: not at all.
func limitedTokens(r *usage.Record) int64 {
	return r.InputTokens + r.CacheWrite5m + r.CacheWrite1h + r.OutputTokens + r.AudioInputTokens + r.AudioOutputTokens +
		r.ImageInputTokens + r.ImageOutputTokens
}

// countTokens adds the tokens a request used to its key's current window.
func (g *Gateway) countTokens(ctx context.Context, call *inference.Call) {
	k := call.Caller.Key
	n := limitedTokens(call.Record)
	if k == nil || n <= 0 || g.tpm(k) == 0 {
		return
	}
	window := g.o.now().Unix() / int64(tokenWindow/time.Second)
	key := counterKey(k.ID, window)
	inference.Background(ctx, 5*time.Second, func(ctx context.Context) {
		if _, err := g.tokens.store.Add(ctx, key, n, 3*tokenWindow); err != nil {
			g.warnLimiter(err)
		}
	})
}
