package cloud

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/seal"
)

// GoogleScope is the OAuth scope Vertex AI takes.
const GoogleScope = "https://www.googleapis.com/auth/cloud-platform"

// defaultTokenURI is Google's token endpoint, for a key without one.
const defaultTokenURI = "https://oauth2.googleapis.com/token"

// ServiceAccount is the JSON key of a Google Cloud service account.
type ServiceAccount struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	TokenURI     string `json:"token_uri"`
}

// ParseServiceAccount reads a service account key file.
func ParseServiceAccount(data []byte) (*ServiceAccount, error) {
	var sa ServiceAccount
	if err := json.Unmarshal(data, &sa, json.RejectUnknownMembers(false)); err != nil {
		return nil, errors.New("cloud: the credential is not a service account key in JSON")
	}
	if sa.Type != "service_account" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, errors.New("cloud: the credential is not a service account key: it needs type service_account, client_email and private_key")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = defaultTokenURI
	}
	return &sa, nil
}

// privateKey reads the key's PEM block, PKCS #8 or PKCS #1.
func (sa *ServiceAccount) privateKey() (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, errors.New("cloud: the service account's private_key is not PEM")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
		return nil, errors.New("cloud: the service account's private key is not RSA")
	}
	k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("cloud: the service account's private key cannot be read")
	}
	return k, nil
}

// TokenSource exchanges a service account's signed assertion for an OAuth
// access token with the JWT bearer grant (RFC 7523) and keeps it until
// shortly before it expires. It is safe for concurrent use.
type TokenSource struct {
	sa     *ServiceAccount
	signer *seal.Signer
	client *http.Client
	now    func() time.Time

	mu     sync.Mutex
	flight *refresh
	token  string
	expiry time.Time
}

// NewTokenSource returns a token source for sa that posts to its token
// URI with client, nil for http.DefaultClient.
func NewTokenSource(sa *ServiceAccount, client *http.Client) (*TokenSource, error) {
	key, err := sa.privateKey()
	if err != nil {
		return nil, err
	}
	ring, err := seal.NewKeyRing(seal.SigningKey{ID: keyID(sa.PrivateKeyID), Algorithm: "RS256", Signer: key})
	if err != nil {
		return nil, fmt.Errorf("cloud: service account key: %w", err)
	}
	ts := &TokenSource{sa: sa, client: client, now: time.Now}
	if ts.client == nil {
		ts.client = http.DefaultClient
	}
	ts.signer, err = seal.NewSigner(seal.SignerConfig{Issuer: sa.ClientEmail, Keys: ring, TTL: time.Hour, Now: func() time.Time { return ts.now() }})
	if err != nil {
		return nil, err
	}
	return ts, nil
}

// keyID is the kid header: the key's ID when it is a valid one, else the
// key's thumbprint, which Google does not need.
func keyID(id string) string {
	for _, c := range id {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return ""
		}
	}
	if len(id) > 128 {
		return ""
	}
	return id
}

// refreshBefore is how long before expiry a token is replaced.
const refreshBefore = 5 * time.Minute

// Token returns an access token, fetching a new one when the cached one
// is missing or about to expire.
func (t *TokenSource) Token(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	t.mu.Lock()
	now := t.now()
	if t.token != "" && now.Before(t.expiry) && (t.flight != nil || now.Add(refreshBefore).Before(t.expiry)) {
		token := t.token
		t.mu.Unlock()
		return token, nil
	}
	f := t.flight
	if f == nil {
		f = &refresh{done: make(chan struct{})}
		t.flight = f
		go func() {
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			token, err := t.fetch(bg)
			t.mu.Lock()
			defer t.mu.Unlock()
			if err != nil && t.token != "" && t.now().Before(t.expiry) {
				token, err = t.token, nil
			}
			f.token, f.err = token, err
			t.flight = nil
			close(f.done)
		}()
	}
	t.mu.Unlock()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-f.done:
		return f.token, f.err
	}
}

type refresh struct {
	done  chan struct{}
	token string
	err   error
}

func (t *TokenSource) fetch(ctx context.Context) (string, error) {
	assertion, err := t.signer.Sign(ctx, seal.Token{Subject: t.sa.ClientEmail, Audience: []string{t.sa.TokenURI}, Scopes: []string{GoogleScope}})
	if err != nil {
		return "", fmt.Errorf("cloud: sign the token request: %w", err)
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.sa.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("cloud: token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("cloud: token request: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(data, &out, json.RejectUnknownMembers(false))
	if resp.StatusCode/100 != 2 || out.AccessToken == "" {
		msg := out.Description
		if msg == "" {
			msg = out.Error
		}
		return "", &TokenError{Status: resp.StatusCode, Message: msg}
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.token, t.expiry = out.AccessToken, t.now().Add(time.Duration(out.ExpiresIn)*time.Second)
	return t.token, nil
}

// TokenError is a token endpoint's refusal.
type TokenError struct {
	Status  int
	Message string
}

func (e *TokenError) Error() string {
	return fmt.Sprintf("cloud: the token endpoint answered %d: %s", e.Status, e.Message)
}
