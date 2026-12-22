package inference

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/providers"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// quotaKey is the key of c's quota: its credential's ID, or its
// provider's when it sends none.
func quotaKey(c Candidate) uuid.UUID {
	if c.Cred != nil {
		return c.Cred.ID
	}
	return c.Up.ID
}

// quotas holds the last quota read of each credential, by quotaKey.
type quotas struct {
	mu     sync.Mutex
	m      map[uuid.UUID]upstream.Quota
	active map[uuid.UUID]bool
}

func (q *quotas) get(id uuid.UUID) (upstream.Quota, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	v, ok := q.m[id]
	return v, ok
}

func (q *quotas) set(v upstream.Quota) {
	q.mu.Lock()
	defer q.mu.Unlock()
	id := v.CredentialID
	if q.active != nil && !q.active[id] {
		return
	}
	old := q.m[id]
	if old.ReadAt != nil && (v.ReadAt == nil || v.ReadAt.Before(*old.ReadAt)) {
		return
	}
	q.m[id] = v
}

// exhausted reports whether c's quota is used up at now, and until when
// it rests: zero when no renewal is known.
func (h *Health) exhausted(c Candidate, now time.Time) (bool, time.Time) {
	q, ok := h.quotas.get(quotaKey(c))
	if !ok {
		return false, time.Time{}
	}
	return q.Exhausted(now)
}

// quotaRank is how the quota strategy orders a candidate.
type quotaRank struct {
	tier    int
	renewal time.Time
	share   float64
}

// compare orders ranks: lower tiers first; in tier 0 the soonest
// renewal, in tier 2 the smallest share used.
func (a quotaRank) compare(b quotaRank) int {
	if a.tier != b.tier {
		return cmp.Compare(a.tier, b.tier)
	}
	switch a.tier {
	case 0:
		return a.renewal.Compare(b.renewal)
	case 2:
		return cmp.Compare(a.share, b.share)
	}
	return 0
}

func (h *Health) quotaRank(c Candidate, now time.Time) quotaRank {
	q, ok := h.quotas.get(quotaKey(c))
	if !ok {
		return quotaRank{tier: 1}
	}
	tier, renewal, share := q.Rank(now)
	return quotaRank{tier, renewal, share}
}

// byQuota returns one of n groups of candidates for the quota strategy:
// a group ranks as its best candidate, the best groups win, and ties are
// broken by weight.
func (h *Health) byQuota(n int, group func(int) []Candidate, weight func(int) int, now time.Time, rnd func(int) int) int {
	ranks := make([]quotaRank, n)
	for i := range n {
		for j, c := range group(i) {
			r := h.quotaRank(c, now)
			if j == 0 || r.compare(ranks[i]) < 0 {
				ranks[i] = r
			}
		}
	}
	best := slices.MinFunc(ranks, quotaRank.compare)
	var ties []int
	for i, r := range ranks {
		if r.compare(best) == 0 {
			ties = append(ties, i)
		}
	}
	if len(ties) == 1 {
		return ties[0]
	}
	return ties[weighted(len(ties), func(i int) int { return weight(ties[i]) }, rnd)]
}

// ApplyQuotas takes quotas read by this or another instance.
func (r *Router) ApplyQuotas(qs ...upstream.Quota) {
	for _, q := range qs {
		r.health.quotas.set(q)
	}
}

// QuotaStatus is a credential's quota as the admin API shows it.
type QuotaStatus = providers.QuotaStatus

// Quotas lists the quotas of the providers that have a quota source, or
// of the one named, each credential whether read yet or not.
func (r *Router) Quotas(name string) []QuotaStatus {
	st := r.State()
	out := []QuotaStatus{}
	now := r.o.Now()
	for _, up := range st.SortedUpstreams() {
		if name != "" && !strings.EqualFold(up.Name, name) {
			continue
		}
		src, _, ok := r.quotaSource(up)
		for _, c := range Credentials(up, routing.Target{}, upstream.Endpoint{}) {
			manual := c.Cred != nil && c.Cred.Balance != nil
			q, seen := r.health.quotas.get(quotaKey(c))
			// Only a linked ChatGPT plan's answers carry its quota; any
			// other credential's last read is a turned-off reader's.
			seen = seen && up.Preset == upstream.PresetChatGPT
			if !ok && !manual && !seen {
				continue
			}
			q.ProviderID, q.CredentialID, q.Provider, q.Credential = up.ID, quotaKey(c), up.Name, c.Label()
			kind := src.Kind
			switch {
			case ok:
			case manual:
				kind = QuotaManual
			default:
				kind = QuotaHeaders
			}
			s := QuotaStatus{Quota: q, Source: kind}
			if spent, until := q.Exhausted(now); spent {
				s.Exhausted = true
				if !until.IsZero() {
					s.RestsUntil = &until
				}
			}
			out = append(out, s)
		}
		for _, q := range r.observed.of(up.ID) {
			s := QuotaStatus{Quota: q, Source: QuotaHeaders}
			if spent, until := q.Exhausted(now); spent {
				s.Exhausted = true
				if !until.IsZero() {
					s.RestsUntil = &until
				}
			}
			out = append(out, s)
		}
	}
	return out
}

// QuotaManual is the source of a credential's quota that only an
// admin's balance gives.
const QuotaManual = "manual"

// QuotaHeaders is the source of a quota that the upstream's answers
// carry in their headers, such as a ChatGPT plan's windows on Codex
// responses.
const QuotaHeaders = "headers"

// observedQuotas holds the plan windows this instance saw in the answers
// to accounts weir keeps no credential of, such as a Codex client's own
// ChatGPT sign-in, by a key of the provider and the account.
type observedQuotas struct {
	mu sync.Mutex
	m  map[uuid.UUID]upstream.Quota
}

// of lists the quotas observed of a provider, by credential label.
func (o *observedQuotas) of(provider uuid.UUID) []upstream.Quota {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []upstream.Quota
	for _, q := range o.m {
		if q.ProviderID == provider {
			out = append(out, q)
		}
	}
	slices.SortFunc(out, func(a, b upstream.Quota) int { return strings.Compare(a.Credential, b.Credential) })
	return out
}

// maxObserved bounds the accounts observed, dropping the least recently
// seen first.
const maxObserved = 1000

// Observe takes a quota an upstream answer told of: of a stored
// credential, as a read would, or of an account weir keeps no credential
// of, keyed by its CredentialID. It returns what was known before.
func (r *Router) Observe(q upstream.Quota) upstream.Quota {
	if prev, stored := r.health.quotas.get(q.CredentialID); stored || r.isCredential(q.CredentialID) {
		r.health.quotas.set(q)
		return prev
	}
	o := &r.observed
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.m == nil {
		o.m = map[uuid.UUID]upstream.Quota{}
	}
	prev := o.m[q.CredentialID]
	if _, ok := o.m[q.CredentialID]; !ok && len(o.m) >= maxObserved {
		var oldest uuid.UUID
		var at time.Time
		for id, v := range o.m {
			if v.ReadAt != nil && (at.IsZero() || v.ReadAt.Before(at)) {
				oldest, at = id, *v.ReadAt
			}
		}
		delete(o.m, oldest)
	}
	o.m[q.CredentialID] = q
	return prev
}

// isCredential reports whether id is a credential of the current
// snapshot, or a provider's that sends none.
func (r *Router) isCredential(id uuid.UUID) bool {
	q := r.health.quotas
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active[id]
}

// quotaSource returns a provider's quota source; none without a reader.
func (r *Router) quotaSource(up *Upstream) (upstream.QuotaSource, string, bool) {
	if r.o.Quota == nil {
		return upstream.QuotaSource{}, "", false
	}
	return r.o.Quota.Source(&up.Provider, up.Endpoints)
}

// QuotaOptions configure the quota poller.
type QuotaOptions struct {
	// Interval is how often the poller looks for credentials to read.
	// Zero means 1m.
	Interval time.Duration
	// Refresh is how often a credential is read when its source sets no
	// interval. Zero means 10m.
	Refresh time.Duration
	// Timeout bounds one read. Zero means 30s.
	Timeout time.Duration
	// Save records a read for every instance; nil keeps it here.
	Save func(ctx context.Context, q upstream.Quota) error
	// Read, when set, is called after each read with the source and the
	// quota before and after it, such as to alert.
	Read func(ctx context.Context, src upstream.QuotaSource, prev, cur upstream.Quota)
	// Spend sums what a credential spent since an admin set its balance;
	// nil leaves admins' balances out.
	Spend SpendReader
	// CNYPerUSD converts spending to a balance in yuan; nil or zero
	// uses 6.68.
	CNYPerUSD func() float64
	// Auth returns how to read the quota of a credential whose secret is
	// an OAuth grant: a current access token and the headers the vendor
	// wants, refreshing the grant when it lapses. nil reads with the
	// secret as it is.
	Auth func(ctx context.Context, c Candidate) (upstream.QuotaAuth, error)
	// Lease and Release hold the lease that lets one instance at a time
	// poll; nil polls in every instance.
	Lease   func(ctx context.Context, ttl time.Duration) (bool, error)
	Release func(ctx context.Context) error
}

// QuotaPoller reads the balances and allowance windows of the providers
// that have a quota source, under a lease so that one instance reads.
type QuotaPoller struct {
	r *Router
	o QuotaOptions
}

// NewQuotaPoller returns a poller of the router's providers.
func (r *Router) NewQuotaPoller(o QuotaOptions) *QuotaPoller {
	o.Interval = cmp.Or(o.Interval, time.Minute)
	o.Refresh = cmp.Or(o.Refresh, 10*time.Minute)
	o.Timeout = cmp.Or(o.Timeout, 30*time.Second)
	return &QuotaPoller{r: r, o: o}
}

// Run polls each interval until ctx ends, while this instance holds the
// lease.
func (p *QuotaPoller) Run(ctx context.Context) error {
	t := time.NewTicker(p.o.Interval)
	defer t.Stop()
	held := false
	defer func() {
		if held && p.o.Release != nil {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := p.o.Release(ctx); err != nil {
				p.r.o.Logger.WarnContext(ctx, "cannot release the quota lease", slog.Any("error", err))
			}
		}
	}()
	for {
		held = p.tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// tick claims the lease and, holding it, reads the credentials that are
// due, in a trace of its own.
func (p *QuotaPoller) tick(ctx context.Context) bool {
	ctx, span := p.r.o.Tracer.Start(ctx, "quota.refresh", trace.WithNewRoot())
	defer span.End()
	held := p.lead(ctx)
	span.SetAttributes(attribute.Bool("weir.lease_held", held))
	if held {
		read := p.Round(ctx, false)
		span.SetAttributes(attribute.Int("weir.quota.reads", len(read)))
	}
	return held
}

func (p *QuotaPoller) lead(ctx context.Context) bool {
	if p.o.Lease == nil {
		return true
	}
	ok, err := p.o.Lease(ctx, 3*p.o.Interval)
	if err != nil {
		p.r.o.Logger.WarnContext(ctx, "cannot claim the quota lease", slog.Any("error", err))
		return false
	}
	return ok
}

// saveTimeout bounds saving one quota, so that a database that hangs
// cannot stall the poller.
const saveTimeout = 10 * time.Second

// Round reads the credentials that are due, or with all every one, and
// returns what it read.
func (p *QuotaPoller) Round(ctx context.Context, all bool) []upstream.Quota {
	return p.read(ctx, "", all)
}

// ReadProvider reads every credential of a provider now.
func (p *QuotaPoller) ReadProvider(ctx context.Context, name string) []upstream.Quota {
	return p.read(ctx, name, true)
}

func (p *QuotaPoller) read(ctx context.Context, name string, all bool) []upstream.Quota {
	st := p.r.State()
	now := p.r.o.Now()
	var out []upstream.Quota
	for _, up := range st.SortedUpstreams() {
		if name != "" && !strings.EqualFold(up.Name, name) {
			continue
		}
		if up.Disabled && name == "" {
			continue
		}
		src, u, ok := p.r.quotaSource(up)
		every := p.o.Refresh
		if d, err := time.ParseDuration(src.Interval); err == nil && d > 0 {
			every = d
		}
		for _, c := range Credentials(up, routing.Target{}, upstream.Endpoint{}) {
			if c.Cred != nil && c.Cred.Disabled && name == "" {
				continue
			}
			manual := c.Cred != nil && c.Cred.Balance != nil && p.o.Spend != nil
			if !ok && !manual {
				continue
			}
			prev, _ := p.r.health.quotas.get(quotaKey(c))
			read := ok && (all || due(prev, every, now))
			// An admin's balance is summed every round: it is one
			// indexed query, and spending moves it all the time.
			if !read && !manual {
				continue
			}
			cur := prev
			if read {
				cur = p.readOne(ctx, src, u, c, prev, now)
			} else {
				cur.ProviderID, cur.CredentialID, cur.Provider, cur.Credential = c.Up.ID, quotaKey(c), c.Up.Name, c.Label()
			}
			if ok {
				cur.LowBalance = nil
				if src.LowBalance > 0 {
					cur.LowBalance = new(src.LowBalance)
				}
			}
			if manual {
				p.estimate(ctx, c, &cur, ok, now)
			}
			p.r.ApplyQuotas(cur)
			if p.o.Save != nil {
				saveCtx, cancel := context.WithTimeout(ctx, saveTimeout)
				err := p.o.Save(saveCtx, cur)
				cancel()
				if err != nil {
					p.r.o.Logger.WarnContext(ctx, "cannot save a quota", slog.String("provider", up.Name), slog.Any("error", err))
				}
			}
			if p.o.Read != nil {
				p.o.Read(ctx, src, prev, cur)
			}
			out = append(out, cur)
		}
	}
	return out
}

// estimate sets an admin's balance, less what the credential spent
// since, on q, unless the vendor's reader gave a balance of its own.
// Without a reader it is the whole quota, read now.
func (p *QuotaPoller) estimate(ctx context.Context, c Candidate, q *upstream.Quota, sourced bool, now time.Time) {
	if sourced && q.Balance != nil && !q.Estimated {
		return
	}
	b := c.Cred.Balance
	from := b.Since
	if from.IsZero() || from.After(now) {
		from = now
	}
	sumCtx, cancel := context.WithTimeout(ctx, sumTimeout)
	// One bucket from when it was set to a second from now, so that the
	// request that just finished counts.
	spent, err := p.o.Spend.CredentialSpend(sumCtx, c.Up.Name, c.Label(), from, now.Sub(from)+time.Second, 1)
	cancel()
	if err != nil {
		p.r.o.Logger.WarnContext(ctx, "cannot sum a credential's spending", slog.String("provider", c.Up.Name),
			slog.String("credential", c.Label()), slog.Any("error", err))
		if !sourced {
			q.Error, q.ErrorAt = truncate("summing the spending: "+err.Error(), 300), &now
		}
		return
	}
	rate := 6.68
	if p.o.CNYPerUSD != nil {
		if r := p.o.CNYPerUSD(); r > 0 {
			rate = r
		}
	}
	var total toll.Amount
	for _, a := range spent {
		total += a
	}
	q.Balance, q.Currency, q.Estimated = new(b.Left(total, rate)), b.Currency, true
	if low, ok := b.LowMark(); ok {
		q.LowBalance = &low
	}
	if !sourced {
		at := now
		q.ReadAt, q.Error, q.ErrorAt, q.Available = &at, "", nil, nil
	}
}

// due reports whether a credential last read as prev should be read at
// now: never read, read every long ago, or a window of it renewed since.
func due(prev upstream.Quota, every time.Duration, now time.Time) bool {
	last := prev.ReadAt
	if prev.ErrorAt != nil && (last == nil || prev.ErrorAt.After(*last)) {
		last = prev.ErrorAt
	}
	if last == nil || now.Sub(*last) >= every {
		return true
	}
	for _, w := range prev.Windows {
		if w.ResetsAt != nil && w.ResetsAt.After(*last) && !now.Before(*w.ResetsAt) {
			return true
		}
	}
	return false
}

// readOne reads one credential; a failed read keeps the last windows
// and records the error.
func (p *QuotaPoller) readOne(ctx context.Context, src upstream.QuotaSource, u string, c Candidate, prev upstream.Quota, now time.Time) upstream.Quota {
	ctx, cancel := context.WithTimeout(ctx, p.o.Timeout)
	defer cancel()
	auth := upstream.QuotaAuth{Token: c.Secret()}
	var err error
	if _, grant := upstream.ParseOAuthGrant(c.Secret()); grant {
		if p.o.Auth == nil {
			err = errors.New("this instance cannot use the linked account to read its quota")
		} else {
			auth, err = p.o.Auth(ctx, c)
		}
	}
	var q upstream.Quota
	if err == nil {
		q, err = p.r.o.Quota.Read(ctx, c.Up.Client, src, u, auth, now)
	}
	if err != nil {
		q = prev
		q.Error, q.ErrorAt = truncate(err.Error(), 300), &now
		p.r.o.Logger.InfoContext(ctx, "quota read failed", slog.String("provider", c.Up.Name),
			slog.String("credential", c.Label()), slog.Any("error", err))
	}
	q.ProviderID, q.CredentialID, q.Provider, q.Credential = c.Up.ID, quotaKey(c), c.Up.Name, c.Label()
	return q
}

// truncate cuts s to at most n bytes of valid UTF-8, never inside a
// character: PostgreSQL refuses text that is not valid UTF-8.
func truncate(s string, n int) string {
	return strings.ToValidUTF8(s[:min(len(s), n)], "")
}
