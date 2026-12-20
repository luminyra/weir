package gateway

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// The headers with which ChatGPT's Codex backend reports a plan's limits
// on every answer, as the Codex client reads them
// (github.com/openai/codex, codex-rs/codex-api/src/rate_limits.rs).
const codexLimitPrefix = "X-Codex-"

// codexLimits reads a ChatGPT plan's windows and credits from the
// headers of an answer: the primary window (five hours) and the
// secondary one (a week), each a percentage used, its length in minutes
// and its renewal in Unix seconds. ok is false when the answer has none.
func codexLimits(h http.Header, now time.Time) (q upstream.Quota, ok bool) {
	for _, which := range []string{"primary", "secondary"} {
		pct, err := strconv.ParseFloat(strings.TrimSpace(h.Get(codexLimitPrefix+which+"-used-percent")), 64)
		if err != nil {
			continue
		}
		w := upstream.QuotaWindow{Name: which, Used: pct, Limit: 100, Unit: "%"}
		if mins, err := strconv.ParseInt(strings.TrimSpace(h.Get(codexLimitPrefix+which+"-window-minutes")), 10, 64); err == nil && mins > 0 {
			w.Name, w.Span = windowName(time.Duration(mins)*time.Minute), mins*60
		}
		if at, err := strconv.ParseInt(strings.TrimSpace(h.Get(codexLimitPrefix+which+"-reset-at")), 10, 64); err == nil && at > 0 {
			t := time.Unix(at, 0).UTC()
			w.ResetsAt = &t
		}
		q.Windows = append(q.Windows, w)
	}
	if b := strings.TrimSpace(h.Get(codexLimitPrefix + "credits-balance")); b != "" && !truthy(h.Get(codexLimitPrefix+"credits-unlimited")) {
		if f, err := strconv.ParseFloat(b, 64); err == nil {
			q.Balance, q.Currency = &f, "credits"
		}
	}
	if len(q.Windows) == 0 && q.Balance == nil {
		return q, false
	}
	at := now
	q.ReadAt = &at
	return q, true
}

func truthy(s string) bool {
	s = strings.TrimSpace(strings.ToLower(s))
	return s == "true" || s == "1"
}

// windowName names a window by its length: 5h, week, 30d, 90m.
func windowName(d time.Duration) string {
	switch {
	case d == 7*24*time.Hour:
		return "week"
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

// copyCodexHeaders passes the plan's limit headers on to the Codex
// client, which shows them in its status.
func copyCodexHeaders(dst, src http.Header) {
	for k, v := range src {
		if strings.HasPrefix(http.CanonicalHeaderKey(k), codexLimitPrefix) && len(v) > 0 {
			dst[http.CanonicalHeaderKey(k)] = v
		}
	}
}

// observeEvery is how often an account's observed quota is saved and
// checked for alerts; the router has every answer's at once.
const observeEvery = time.Minute

// planObserver throttles what answers tell of plan quotas.
type planObserver struct {
	mu   sync.Mutex
	last map[uuid.UUID]time.Time
}

// due reports whether the quota of id was not passed on since every.
func (o *planObserver) due(id uuid.UUID, now time.Time, every time.Duration) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.last == nil {
		o.last = map[uuid.UUID]time.Time{}
	}
	if t, ok := o.last[id]; ok && now.Sub(t) < every {
		return false
	}
	if len(o.last) > 4*maxObservedAccounts {
		clear(o.last)
	}
	o.last[id] = now
	return true
}

// maxObservedAccounts sizes the throttle's memory like the router's.
const maxObservedAccounts = 1000

// accountKey is the quota key of an account weir keeps no credential of:
// a UUID derived from the provider and the account.
func accountKey(provider uuid.UUID, account string) uuid.UUID {
	sum := sha256.Sum256([]byte(provider.String() + "|" + account))
	var id uuid.UUID
	copy(id[:], sum[:16])
	id[6] = id[6]&0x0f | 0x80 // version 8, custom
	id[8] = id[8]&0x3f | 0x80 // RFC 9562 variant
	return id
}

// observePlan takes the plan limits an answer to cand carried: of its
// stored credential for a linked ChatGPT plan, or, for a Codex client's
// own sign-in, of the member's ChatGPT account. Every answer updates
// the router; once a minute a credential's is saved for every instance,
// and either alerts as a read would.
func (g *Gateway) observePlan(ctx context.Context, cand inference.Candidate, p *Principal, account string, h http.Header) {
	now := g.o.now()
	q, ok := codexLimits(h, now)
	if !ok {
		return
	}
	q.ProviderID, q.Provider = cand.Up.ID, cand.Up.Name
	stored := cand.Cred != nil
	if stored {
		q.CredentialID, q.Credential = cand.Cred.ID, cand.Label()
	} else {
		q.CredentialID = accountKey(cand.Up.ID, account)
		q.Credential = p.Member.Name
		if account != "" {
			q.Credential += "/" + shortAccount(account)
		}
	}
	prev := g.router.Observe(q)
	if !g.observer.due(q.CredentialID, now, observeEvery) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if stored && g.o.SaveQuota != nil {
			if err := g.o.SaveQuota(ctx, q); err != nil {
				g.o.Logger.WarnContext(ctx, "cannot save a quota", "provider", q.Provider, "error", err)
			}
		}
		if g.o.QuotaRead != nil {
			g.o.QuotaRead(ctx, upstream.QuotaSource{Kind: inference.QuotaHeaders}, prev, q)
		}
	}()
}

// shortAccount shortens a ChatGPT account ID for a label.
func shortAccount(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
