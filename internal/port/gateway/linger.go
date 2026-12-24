package gateway

import (
	"cmp"
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// The limits of the answers read on unless Options sets them.
const (
	defaultLingerLimit        = 100
	defaultLingerLimitPerUser = 5
)

// Why an answer is not read on, in the log and the metric.
const (
	lingerUser        = "user"
	lingerApplication = "application"
	lingerCredential  = "credential"
)

// lingering counts the answers read on without their client.
type lingering struct {
	mu   sync.Mutex
	held map[string]int
	told throttle
	// stopped is closed when weir shuts down.
	stopped chan struct{}
	stop    sync.Once
}

func newLingering() *lingering {
	return &lingering{held: map[string]int{}, stopped: make(chan struct{})}
}

// share is a holder of answers read on, and how many it may have at once.
type share struct {
	by, id string
	limit  int
}

// take counts one more answer for all of the shares, or for none, and then
// says whose limit is reached.
func (l *lingering) take(shares []share) (full string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range shares {
		if l.held[s.by+s.id] >= s.limit {
			return s.by
		}
	}
	for _, s := range shares {
		l.held[s.by+s.id]++
	}
	return ""
}

func (l *lingering) free(shares []share) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range shares {
		if l.held[s.by+s.id]--; l.held[s.by+s.id] <= 0 {
			delete(l.held, s.by+s.id)
		}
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
//
// A user has only a few such answers at once, so that none takes the places
// of the others, and a credential gives at most half of its slots to them,
// since other applications may wait for those.
func (x *exchange) linger() (done func()) {
	g := x.g
	if !x.call.Durable(g.o.Ledger) || g.o.LingerTimeout <= 0 {
		return func() {}
	}
	app, key, user := x.call.Caller.Application, x.call.Caller.Key.ID, x.call.Record.EndUser
	person := "key " + key
	if user != "" {
		person = "end user " + user
	}
	x.client = x.r.Context()
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(x.client))
	x.r = x.r.WithContext(ctx)
	unwatch := context.AfterFunc(x.client, func() {
		defer cancel(context.Cause(x.client))
		s := x.current.Load()
		if s == nil || !s.sent.Load() {
			return
		}
		shares := []share{{lingerUser, app.ID.String() + person, cmp.Or(g.o.LingerLimitPerUser, defaultLingerLimitPerUser)},
			{lingerApplication, app.ID.String(), cmp.Or(g.o.LingerLimit, defaultLingerLimit)}}
		if c := s.cand.Cred; c != nil && c.MaxConcurrency > 0 {
			shares = append(shares, share{lingerCredential, c.ID.String(), c.MaxConcurrency / 2})
		}
		if full := g.linger.take(shares); full != "" {
			g.o.Metrics.notReadOn(ctx, app.Name, full)
			if g.linger.told.due(full+app.ID.String(), time.Now()) {
				// The user's ID is the application's secret: only the key is named.
				g.o.Logger.WarnContext(ctx, "an answer whose client left is not read on, and its cost is estimated: too many already are",
					slog.String("application", app.Name), slog.String("limit", full), slog.String("key_id", key),
					slog.String("provider", s.cand.Up.Name), slog.String("credential", s.cand.Label()))
			}
			return
		}
		defer g.linger.free(shares)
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

// guessUnseen raises an estimate, for an application that charges for its
// usage, to what the model may have reasoned without showing it, by the
// time it was seen to reason and the speed its target was measured to write
// at. It would rather miss some than charge for what never happened: a
// request the provider has not begun to answer is not guessed at.
func (x *exchange) guessUnseen(s *attemptState) {
	if x.op != upstream.OpGenerate || !x.call.Durable(x.g.o.Ledger) || !x.mayBeLow(s) {
		return
	}
	rate := float64(x.g.o.UnseenRate)
	if sp, ok := x.g.health.Speed(s.cand.TargetID()); ok && sp.TPS > 0 {
		rate = sp.TPS
	}
	// Chat Completions and Gemini do not tell when a model reasons: with
	// them it is until the first word.
	d := s.cand.Endpoint.Dialect
	tells := d == upstream.DialectAnthropic || d == upstream.DialectResponses
	n := min(int64(s.tally.Reasoned(time.Now(), tells).Seconds()*rate), int64(x.g.o.UnseenLimit))
	n += s.tally.Written()
	if limit := cmp.Or(x.maxOutput, s.cand.Output); limit > 0 {
		n = min(n, int64(limit))
	}
	s.usage.Output = max(s.usage.Output, n)
}
