// Package signin keeps the OAuth sign-ins that wait for their callback.
package signin

import (
	"sync"
	"time"
	"uuid"
)

// maxPending bounds the sign-ins under way in one process.
const maxPending = 128

// Attempt is a sign-in that Owner started for the account of Provider.
type Attempt struct {
	Owner, Provider uuid.UUID
	Nonce, Verifier string
	Expires         time.Time
}

// Pending holds the attempts of one replica by their OAuth state. The zero
// value is ready to use.
type Pending struct {
	mu      sync.Mutex
	byState map[string]Attempt
}

// Add keeps a until it expires, in place of the owner's earlier attempt for
// the same provider. It reports false when too many are under way.
func (p *Pending) Add(state string, a Attempt) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for s, b := range p.byState {
		if !now.Before(b.Expires) || b.Owner == a.Owner && b.Provider == a.Provider {
			delete(p.byState, s)
		}
	}
	if len(p.byState) >= maxPending {
		return false
	}
	if p.byState == nil {
		p.byState = map[string]Attempt{}
	}
	p.byState[state] = a
	return true
}

// Take removes and returns the attempt with state, unless it expired or
// belongs to another owner or provider, whose attempt stays.
func (p *Pending) Take(state string, owner, provider uuid.UUID) (Attempt, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, ok := p.byState[state]
	if !ok || a.Owner != owner || a.Provider != provider || !time.Now().Before(a.Expires) {
		return Attempt{}, false
	}
	delete(p.byState, state)
	return a, true
}
