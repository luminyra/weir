package gateway

import (
	"context"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
)

// CredentialPacer spaces the upstream calls on a credential across
// gateway instances.
type CredentialPacer interface {
	// PaceCredential reserves the next start of a call of a kind on a
	// credential, every interval apart, when it comes within maxWait, and
	// returns how long to wait for it. When it comes later it reserves
	// nothing and returns false, with how long it would have waited.
	PaceCredential(ctx context.Context, id uuid.UUID, kind string, interval, maxWait time.Duration) (time.Duration, bool, error)
}

// localPacer paces in this process alone, for a gateway without a shared
// pacer.
type localPacer struct {
	mu   sync.Mutex
	next map[paceKey]time.Time
}

type paceKey struct {
	id   uuid.UUID
	kind string
}

func (p *localPacer) PaceCredential(_ context.Context, id uuid.UUID, kind string, interval, maxWait time.Duration) (time.Duration, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if p.next == nil {
		p.next = map[paceKey]time.Time{}
	}
	k := paceKey{id, kind}
	at := now
	if t := p.next[k]; t.After(now) {
		at = t
	}
	wait := at.Sub(now)
	if wait > maxWait {
		return wait, false, nil
	}
	p.next[k] = at.Add(interval)
	// Forget the credentials whose next start has passed.
	if len(p.next) > 1024 {
		for k, t := range p.next {
			if t.Before(now) {
				delete(p.next, k)
			}
		}
	}
	return wait, true, nil
}

// pace waits for the next start of a call of a kind on c's credential,
// as long as maxWait at most, and returns how long it waited. It returns
// false, without waiting, when the next start is later, with how long
// that is, and the context's cause when it ends while waiting.
func (g *Gateway) pace(ctx context.Context, c inference.Candidate, kind string, maxWait time.Duration) (time.Duration, bool, error) {
	if c.Cred == nil {
		return 0, true, nil
	}
	interval := c.Cred.Pace(kind)
	if interval <= 0 {
		return 0, true, nil
	}
	wait, ok, err := g.pacer.PaceCredential(ctx, c.Cred.ID, kind, interval, maxWait)
	if err != nil || !ok || wait <= 0 {
		return wait, ok, err
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-t.C:
		return wait, true, nil
	case <-ctx.Done():
		return wait, false, context.Cause(ctx)
	}
}
