package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/weir/internal/adapter/cloud"
	"github.com/luminyra/weir/internal/adapter/provider"
)

// tokens keeps a Vertex AI token source per service account key, so that
// an access token lasts across requests and snapshots.
type tokens struct {
	mu      sync.Mutex
	sources map[string]tokenSource // by hash of the key
}

type tokenSource struct {
	client *http.Client
	*cloud.TokenSource
}

func (t *tokens) source(credential string, client *http.Client) (*cloud.TokenSource, error) {
	sum := sha256.Sum256([]byte(credential))
	k := hex.EncodeToString(sum[:])
	t.mu.Lock()
	defer t.mu.Unlock()
	if ts, ok := t.sources[k]; ok && ts.client == client {
		return ts.TokenSource, nil
	}
	sa, err := cloud.ParseServiceAccount([]byte(credential))
	if err != nil {
		return nil, err
	}
	ts, err := cloud.NewTokenSource(sa, client)
	if err != nil {
		return nil, err
	}
	if t.sources == nil {
		t.sources = map[string]tokenSource{}
	}
	t.sources[k] = tokenSource{client, ts}
	return ts, nil
}

// credentialError is an upstream credential that cannot be used, such as
// a service account key that Google refuses. It disables the credential.
type credentialError struct{ err error }

func (e *credentialError) Error() string { return e.err.Error() }
func (e *credentialError) Unwrap() error { return e.err }

// authorize sets the credential of an upstream request whose body is set
// and final: a static key, a Vertex AI access token, or an AWS signature.
// cred is the secret of one of the provider's credentials.
func (g *Gateway) authorize(ctx context.Context, req *http.Request, up *Upstream, ep provider.Endpoint, cred string, body []byte) error {
	switch ep.Platform {
	case upstream.PlatformVertex:
		if !strings.HasPrefix(strings.TrimSpace(cred), "{") {
			// An access token minted elsewhere, such as by gcloud.
			if cred != "" {
				req.Header.Set("Authorization", "Bearer "+cred)
			}
			return nil
		}
		ts, err := g.tokens.source(cred, up.Client)
		if err != nil {
			return &credentialError{err}
		}
		tok, err := ts.Token(ctx)
		var te *cloud.TokenError
		if errors.As(err, &te) && te.Status/100 == 4 && te.Status != http.StatusTooManyRequests {
			return &credentialError{err}
		}
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	case upstream.PlatformBedrock:
		if creds, ok := cloud.ParseAWSCredentials(cred); ok {
			return cloud.SignV4(req, body, creds, ep.Region, "bedrock", g.o.now())
		}
		if cred != "" {
			// A Bedrock API key.
			req.Header.Set("Authorization", "Bearer "+cred)
		}
	default:
		ep.Authorize(req.Header, cred)
	}
	return nil
}
