package inference

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// SpendReader sums what a credential spent: the cost of the requests the
// usage log records for a provider and credential label, in n buckets of
// bucket from from. *persistence.Store implements it.
type SpendReader interface {
	CredentialSpend(ctx context.Context, provider, credential string, from time.Time, bucket time.Duration, n int) ([]toll.Amount, error)
}

// capSpend is what a capped credential spent in its window's buckets, as
// last summed and added to since.
type capSpend struct {
	window  string
	span    upstream.CapSpan
	buckets []toll.Amount
	// alerted is until when the cap held when a sum last alerted.
	alerted time.Time
}

// settle says what c spent and until when its cap holds, zero when it
// does not.
func (s capSpend) settle(c upstream.SpendCap) (toll.Amount, time.Time) {
	return s.span.Settle(s.buckets, c.Max())
}

// merge raises each bucket of a fresh sum to what prev, the last sum with
// what was added to it since, holds for the same stretch of time.
func (s *capSpend) merge(prev capSpend) {
	if prev.span.Bucket != s.span.Bucket || s.span.Bucket <= 0 {
		return
	}
	for i := range s.buckets {
		off := s.span.From.Add(time.Duration(i) * s.span.Bucket).Sub(prev.span.From)
		if off < 0 || off%prev.span.Bucket != 0 {
			continue
		}
		if j := int(off / prev.span.Bucket); j < len(prev.buckets) {
			s.buckets[i] = max(s.buckets[i], prev.buckets[j])
		}
	}
}

// spends holds the spending of capped credentials, by credential ID.
type spends struct {
	mu sync.Mutex
	m  map[uuid.UUID]capSpend
}

func (s *spends) get(id uuid.UUID) (capSpend, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[id]
	return v, ok
}

// capped reports whether c's credential reached its spend cap at now,
// and until when the cap holds.
func (h *Health) capped(c Candidate, now time.Time) (bool, time.Time) {
	if c.Cred == nil || c.Cred.SpendCap == nil {
		return false, time.Time{}
	}
	s, ok := h.spends.get(c.Cred.ID)
	if !ok || s.window != c.Cred.SpendCap.Window {
		return false, time.Time{}
	}
	_, until := s.settle(*c.Cred.SpendCap)
	if until.After(now) {
		return true, until
	}
	return false, time.Time{}
}

// SpendStatus is what a capped credential spent in its window and, while
// its cap holds, until when; ok is false before it was first summed or
// without a cap.
func (r *Router) SpendStatus(c upstream.Credential) (spent toll.Amount, until time.Time, ok bool) {
	if c.SpendCap == nil {
		return 0, time.Time{}, false
	}
	s, found := r.health.spends.get(c.ID)
	if !found || s.window != c.SpendCap.Window {
		return 0, time.Time{}, false
	}
	spent, until = s.settle(*c.SpendCap)
	if !until.After(r.o.Now()) {
		until = time.Time{}
	}
	return spent, until, true
}

// AddSpend counts the cost of a request a provider's credential, by
// label, served at a time, until the next sum reads it from the usage
// log, so that this instance notices a cap at once.
func (r *Router) AddSpend(provider, label string, at time.Time, cost toll.Amount) {
	if cost <= 0 || label == "" {
		return
	}
	up, ok := r.State().Upstream(provider)
	if !ok {
		return
	}
	i := slices.IndexFunc(up.Pool, func(c upstream.Credential) bool { return c.Label == label })
	if i < 0 || up.Pool[i].SpendCap == nil {
		return
	}
	s := r.health.spends
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[up.Pool[i].ID]
	if !ok || at.Before(v.span.From) || v.span.Bucket <= 0 {
		return
	}
	b := int(at.Sub(v.span.From) / v.span.Bucket)
	if b >= len(v.buckets) {
		return
	}
	v.buckets = slices.Clone(v.buckets)
	v.buckets[b] += cost
	s.m[up.Pool[i].ID] = v
}

// SpendCapOptions configure the spend cap reader.
type SpendCapOptions struct {
	// Reader sums the usage log.
	Reader SpendReader
	// Location is the time zone of calendar windows; nil is UTC.
	Location *time.Location
	// Interval is how often the spending is summed. Zero means 30s.
	Interval time.Duration
	// Capped, when set, is called when a sum finds a credential at its
	// cap that was not before, such as to alert.
	Capped func(ctx context.Context, provider, credential string, spent, max toll.Amount, window string, until time.Time)
}

// SpendCaps sums the spending of the credentials that have a spend cap,
// each instance for itself.
type SpendCaps struct {
	r *Router
	o SpendCapOptions
}

// NewSpendCaps returns a reader of the router's capped credentials.
func (r *Router) NewSpendCaps(o SpendCapOptions) *SpendCaps {
	o.Interval = cmp.Or(o.Interval, 30*time.Second)
	if o.Location == nil {
		o.Location = time.UTC
	}
	return &SpendCaps{r: r, o: o}
}

// Run sums each interval until ctx ends.
func (p *SpendCaps) Run(ctx context.Context) error {
	t := time.NewTicker(p.o.Interval)
	defer t.Stop()
	for {
		p.Round(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// sumTimeout bounds one credential's sum, so that a database that hangs
// cannot stall the reader.
const sumTimeout = 10 * time.Second

// Round sums the spending of every capped credential now, keeping the
// last sum of one whose sum fails, and forgets the credentials no longer
// capped. Each bucket of a sum keeps what this instance counted for it
// when that is more: what AddSpend added while the sum ran, and what the
// usage writer has yet to write, are not in the usage log. A request that
// finishes just as its record is summed may so count twice until its
// bucket leaves the window, which errs toward resting the credential.
func (p *SpendCaps) Round(ctx context.Context) {
	st := p.r.State()
	now := p.r.o.Now()
	type job struct {
		up   *Upstream
		cred upstream.Credential
	}
	var jobs []job
	for _, up := range st.SortedUpstreams() {
		for _, c := range up.Pool {
			if c.SpendCap != nil {
				jobs = append(jobs, job{up, c})
			}
		}
	}
	s := p.r.health.spends
	keep := map[uuid.UUID]bool{}
	for _, j := range jobs {
		keep[j.cred.ID] = true
		span, ok := j.cred.SpendCap.Span(now, p.o.Location)
		if !ok {
			continue
		}
		sumCtx, cancel := context.WithTimeout(ctx, sumTimeout)
		buckets, err := p.o.Reader.CredentialSpend(sumCtx, j.up.Name, j.cred.Label, span.From, span.Bucket, span.N)
		cancel()
		if err != nil {
			p.r.o.Logger.WarnContext(ctx, "cannot sum a credential's spending", slog.String("provider", j.up.Name),
				slog.String("credential", j.cred.Label), slog.Any("error", err))
			continue
		}
		cur := capSpend{window: j.cred.SpendCap.Window, span: span, buckets: slices.Clone(buckets)}
		s.mu.Lock()
		if prev, had := s.m[j.cred.ID]; had && prev.window == cur.window {
			cur.alerted = prev.alerted
			cur.merge(prev)
		}
		spent, until := cur.settle(*j.cred.SpendCap)
		// A sum that finds the credential capped alerts once, until the
		// cap it alerted for lapses.
		alert := until.After(now) && !cur.alerted.After(now)
		if alert {
			cur.alerted = until
		}
		s.m[j.cred.ID] = cur
		s.mu.Unlock()
		if !alert || p.o.Capped == nil {
			continue
		}
		p.o.Capped(ctx, j.up.Name, j.cred.Label, spent, j.cred.SpendCap.Max(), j.cred.SpendCap.Window, until)
	}
	s.mu.Lock()
	for id := range s.m {
		if !keep[id] {
			delete(s.m, id)
		}
	}
	s.mu.Unlock()
}
