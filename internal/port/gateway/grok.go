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

func (t *sharedTokens) get(id uuid.UUID) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.tokens[id]
	return v.access, ok && time.Until(v.expires) > SharedAhead
}

func (t *sharedTokens) put(id uuid.UUID, access string, expires time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tokens == nil || len(t.tokens) >= 1024 {
		t.tokens = map[uuid.UUID]sharedToken{}
	}
	t.tokens[id] = sharedToken{access, expires}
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
	token, ok := g.shared.get(c.Cred.ID)
	if !ok {
		grant, err := g.o.SharedToken(ctx, c.Cred.ID, c.Up.Client)
		if err != nil {
			return err
		}
		token = grant.Access
		g.shared.put(c.Cred.ID, token, grant.Expires)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range upstream.GrokHeaders {
		if req.Header.Get(k) == "" {
			req.Header.Set(k, v)
		}
	}
	return nil
}
