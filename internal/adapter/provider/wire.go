package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/adapter/cloud"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Wire reaches providers for the gateway: it resolves their endpoints,
// builds the URL and body of each operation, sets credentials, including
// the cloud platforms' tokens and signatures, and reads their event
// streams. It keeps a Vertex AI token source per service account key, so
// that an access token lasts across requests and snapshots. It is safe
// for concurrent use.
type Wire struct {
	mu        sync.Mutex
	nextSweep time.Time
	sources   map[string]tokenSource // by hash of the key
}

// NewWire returns a wire.
func NewWire() *Wire { return &Wire{} }

// Endpoints resolves p's endpoints; see [Endpoints].
func (*Wire) Endpoints(p *upstream.Provider) (map[string]Endpoint, error) { return Endpoints(p) }

// URL returns the URL of an operation; see [URL].
func (*Wire) URL(e Endpoint, op Op, model string, stream bool) string {
	return URL(e, op, model, stream)
}

// Shape adapts a request body to the endpoint's platform; see [Shape].
func (*Wire) Shape(e Endpoint, op Op, body []byte, beta []string) ([]byte, error) {
	return Shape(e, op, body, beta)
}

// Events returns a streamed response body as server-sent events: Bedrock's
// event stream converted, any other as it is.
func (*Wire) Events(e Endpoint, body io.ReadCloser) io.ReadCloser {
	if e.Platform == upstream.PlatformBedrock {
		return cloud.BedrockSSE(body)
	}
	return body
}

type tokenSource struct {
	used   time.Time
	client *http.Client
	*cloud.TokenSource
}

func (w *Wire) source(credential string, client *http.Client) (*cloud.TokenSource, error) {
	sum := sha256.Sum256([]byte(credential))
	k := hex.EncodeToString(sum[:])
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	if !now.Before(w.nextSweep) {
		for key, v := range w.sources {
			if now.Sub(v.used) >= time.Hour {
				delete(w.sources, key)
			}
		}
		w.nextSweep = now.Add(10 * time.Minute)
	}
	if ts, ok := w.sources[k]; ok && ts.client == client {
		ts.used = now
		w.sources[k] = ts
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
	if w.sources == nil {
		w.sources = map[string]tokenSource{}
	}
	if _, exists := w.sources[k]; !exists && len(w.sources) >= 1024 {
		for key := range w.sources {
			delete(w.sources, key)
			break
		}
	}
	w.sources[k] = tokenSource{now, client, ts}
	return ts, nil
}

// Authorize sets the credential of an upstream request whose body is set
// and final: a static key, a Vertex AI access token, or an AWS signature
// for now. cred is the secret of one of the provider's credentials, and
// client the provider's, which fetches Vertex AI tokens. A credential
// that cannot be used fails with an [upstream.CredentialError].
func (w *Wire) Authorize(ctx context.Context, req *http.Request, client *http.Client, e Endpoint, cred string, body []byte, now time.Time) error {
	switch e.Platform {
	case upstream.PlatformVertex:
		if !strings.HasPrefix(strings.TrimSpace(cred), "{") {
			// An access token minted elsewhere, such as by gcloud.
			if cred != "" {
				req.Header.Set("Authorization", "Bearer "+cred)
			}
			return nil
		}
		ts, err := w.source(cred, client)
		if err != nil {
			return &upstream.CredentialError{Err: err}
		}
		tok, err := ts.Token(ctx)
		if te, ok := errors.AsType[*cloud.TokenError](err); ok && te.Status/100 == 4 && te.Status != http.StatusTooManyRequests {
			return &upstream.CredentialError{Err: err}
		}
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	case upstream.PlatformBedrock:
		if creds, ok := cloud.ParseAWSCredentials(cred); ok {
			return cloud.SignV4(req, body, creds, e.Region, "bedrock", now)
		}
		if cred != "" {
			// A Bedrock API key.
			req.Header.Set("Authorization", "Bearer "+cred)
		}
	default:
		Authorize(e, req.Header, cred)
	}
	return nil
}
