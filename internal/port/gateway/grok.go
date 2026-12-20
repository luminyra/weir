package gateway

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// sharedTokens keeps the access tokens of shared OAuth credentials
// between requests, so that a request reads the store only when a token
// nears its expiry.
type sharedTokens struct {
	mu     sync.Mutex
	tokens map[uuid.UUID]sharedToken
}

type sharedToken struct {
	access  string
	expires time.Time
}

// SharedAhead is how long before its expiry a cached shared token is read
// again; the store should refresh it within the same margin.
const SharedAhead = 10 * time.Minute

// maxSharedTokens bounds the cache.
const maxSharedTokens = 1024

func (t *sharedTokens) get(id uuid.UUID, now time.Time) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.tokens[id]
	return v.access, ok && v.expires.Sub(now) > SharedAhead
}

func (t *sharedTokens) put(id uuid.UUID, access string, expires, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tokens == nil {
		t.tokens = map[uuid.UUID]sharedToken{}
	}
	if _, ok := t.tokens[id]; !ok && len(t.tokens) >= maxSharedTokens {
		// Drop the tokens get would not return; only when that frees
		// nothing, all of them.
		for k, v := range t.tokens {
			if v.expires.Sub(now) <= SharedAhead {
				delete(t.tokens, k)
			}
		}
		if len(t.tokens) >= maxSharedTokens {
			clear(t.tokens)
		}
	}
	t.tokens[id] = sharedToken{access, expires}
}

// forget drops the token of a credential the upstream refused, so that
// the next request or probe reads the store again, as after the account
// was linked again.
func (t *sharedTokens) forget(id uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.tokens, id)
}

// authorize sets the credential of an upstream request for c: a shared
// OAuth grant's current access token for a Grok subscription, the wire's
// credential for any other provider.
func (g *Gateway) authorize(ctx context.Context, req *http.Request, c inference.Candidate, body []byte) error {
	if c.Up.Preset != upstream.PresetGrok {
		return g.o.Wire.Authorize(ctx, req, c.Up.Client, c.Endpoint, c.Secret(), body, g.o.now())
	}
	if c.Cred == nil {
		return &upstream.CredentialError{Err: errors.New("no Grok account is linked; link one by device authorization")}
	}
	if g.o.SharedToken == nil {
		return errors.New("this weir cannot use linked Grok accounts")
	}
	token, ok := g.shared.get(c.Cred.ID, g.o.now())
	if !ok {
		grant, err := g.o.SharedToken(ctx, c.Cred.ID, c.Up.Client)
		if err != nil {
			return err
		}
		token = grant.Access
		g.shared.put(c.Cred.ID, token, grant.Expires, g.o.now())
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range upstream.GrokHeaders {
		if req.Header.Get(k) == "" {
			req.Header.Set(k, v)
		}
	}
	return nil
}
