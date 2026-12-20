// Package chatgpt implements OpenAI's open-source Sign in with ChatGPT grant.
package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

const (
	issuer   = "https://auth.openai.com"
	callback = "http://127.0.0.1:1455/auth/callback"
	resource = "https://api.openai.com/v1"
	scope    = "chatgpt.tokens.use.direct"
)

var client = &http.Client{
	Timeout: 12 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var keys = seal.JWKS(issuer+"/.well-known/jwks.json", seal.JWKSConfig{Client: client})

type attempt struct {
	owner, provider uuid.UUID
	nonce, verifier string
	expires         time.Time
}

// Flow holds short-lived OAuth attempts. Login must complete on the same
// Weir replica that started the attempt.
type Flow struct {
	mu      sync.Mutex
	pending map[string]attempt
}

func random() string {
	var data [32]byte
	rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

// Begin returns the URL to open in the system browser.
func (f *Flow) Begin(owner, provider uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if f.pending == nil {
		f.pending = make(map[string]attempt)
	}
	for state, a := range f.pending {
		if !now.Before(a.expires) || (a.owner == owner && a.provider == provider) {
			delete(f.pending, state)
		}
	}
	if len(f.pending) >= 128 {
		return "", domain.Invalid("oauth", "too many active sign-ins")
	}
	state, nonce, verifier := random(), random(), random()
	f.pending[state] = attempt{owner, provider, nonce, verifier, now.Add(10 * time.Minute)}
	challenge := sha256.Sum256([]byte(verifier))
	// The provider row is stable across restarts of this self-hosted runtime.
	sum := sha256.Sum256([]byte("weir chatgpt host:" + provider.String()))
	var host uuid.UUID
	copy(host[:], sum[:16])
	host[6], host[8] = host[6]&0x0f|0x40, host[8]&0x3f|0x80
	query := url.Values{
		"client_id": {"dynamic_agent_client"}, "agent_name_hint": {"Weir"},
		"ext_agent_host_id": {"urn:uuid:" + host.String()}, "redirect_uri": {callback},
		"response_type": {"code"}, "scope": {"openid profile email offline_access resource.invoke " + scope},
		"resource": {resource}, "state": {state}, "nonce": {nonce},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	return issuer + "/api/accounts/authorize?" + query.Encode(), nil
}

// Complete consumes only a callback issued for this owner and provider.
func (f *Flow) Complete(ctx context.Context, owner, provider uuid.UUID, input string) (upstream.OAuthGrant, error) {
	invalid := domain.Invalid("callback", "paste the complete callback URL from the ChatGPT sign-in")
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.EscapedPath() != "/auth/callback" || u.Scheme != "http" || u.Host != "127.0.0.1:1455" {
		return upstream.OAuthGrant{}, invalid
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["state"]) != 1 {
		return upstream.OAuthGrant{}, invalid
	}
	state := q.Get("state")
	f.mu.Lock()
	a, ok := f.pending[state]
	ok = ok && a.owner == owner && a.provider == provider && time.Now().Before(a.expires)
	if ok {
		delete(f.pending, state)
	}
	f.mu.Unlock()
	if !ok {
		return upstream.OAuthGrant{}, domain.Invalid("callback", "this sign-in expired or does not match; start again")
	}
	if q.Get("error") != "" {
		return upstream.OAuthGrant{}, domain.Invalid("callback", "ChatGPT authorization was not completed")
	}
	id := q.Get("client_id")
	if len(q["client_id"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || !strings.HasPrefix(id, "oaiapp_") {
		return upstream.OAuthGrant{}, invalid
	}
	t, err := exchange(ctx, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {id}, "code": {q.Get("code")},
		"code_verifier": {a.verifier}, "redirect_uri": {callback}, "resource": {resource},
	})
	if err != nil {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "OpenAI could not complete authorization; start a new sign-in")
	}
	v, err := seal.NewVerifier(seal.VerifierConfig{Issuer: issuer, Audience: []string{id}, Algorithms: []string{"RS256"}, Keys: keys})
	if err != nil {
		return upstream.OAuthGrant{}, err
	}
	claims, err := v.Verify(ctx, t.IDToken)
	var nonce string
	if err != nil || json.Unmarshal(claims.Raw["nonce"], &nonce) != nil || subtle.ConstantTimeCompare([]byte(nonce), []byte(a.nonce)) != 1 {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "OpenAI account identity could not be verified")
	}
	if t.Refresh == "" || !slices.Contains(strings.Fields(t.Scope), scope) {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "ChatGPT plan usage was not granted")
	}
	return upstream.OAuthGrant{Owner: owner, ClientID: id, Subject: claims.Subject, Access: t.Access,
		Refresh: t.Refresh, Expires: expires(t.Lifetime)}, nil
}

type tokenResponse struct {
	IDToken  string `json:"id_token"`
	Access   string `json:"access_token"`
	Refresh  string `json:"refresh_token"`
	Scope    string `json:"scope"`
	Lifetime int64  `json:"expires_in"`
}

func exchange(ctx context.Context, q url.Values) (tokenResponse, error) {
	var t tokenResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/api/accounts/oauth/token", strings.NewReader(q.Encode()))
	if err != nil {
		return t, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return t, errors.New("OpenAI token service is unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if refused(res.StatusCode) {
			return t, errRefused
		}
		return t, errors.New("OpenAI token service refused the grant")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil || json.Unmarshal(body, &t) != nil || t.Access == "" || t.Lifetime <= 0 {
		return t, errors.New("invalid OpenAI token response")
	}
	return t, nil
}

// errRefused is a grant the token service rejected, rather than failed to
// answer.
var errRefused = errors.New("OpenAI token service refused the grant")

// refused reports whether an OAuth token endpoint's status rejects the
// grant itself, as invalid_grant (400) or a revoked client (401, 403) do.
func refused(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden
}

func expires(seconds int64) time.Time {
	return time.Now().Add(time.Duration(min(seconds, 86400)) * time.Second)
}

// Refresh exchanges a stored refresh token for a current grant. A refresh
// token OpenAI rejects, or a grant without plan usage, fails with an
// [upstream.CredentialError], so the credential is turned off until the
// account is linked again.
func Refresh(ctx context.Context, grant upstream.OAuthGrant) (upstream.OAuthGrant, error) {
	t, err := exchange(ctx, url.Values{
		"grant_type": {"refresh_token"}, "client_id": {grant.ClientID}, "refresh_token": {grant.Refresh}, "resource": {resource},
	})
	if errors.Is(err, errRefused) {
		return grant, &upstream.CredentialError{Err: errors.New("OpenAI refused to refresh the ChatGPT sign-in; link the account again")}
	}
	if err != nil {
		return grant, err
	}
	if t.Scope != "" && !slices.Contains(strings.Fields(t.Scope), scope) {
		return grant, &upstream.CredentialError{Err: errors.New("ChatGPT plan usage is no longer authorized; link the account again")}
	}
	grant.Access, grant.Expires = t.Access, expires(t.Lifetime)
	if t.Refresh != "" {
		grant.Refresh = t.Refresh
	}
	return grant, nil
}
