// Package grok links a Grok subscription (SuperGrok or X Premium+) through
// xAI's OAuth device authorization, the grant the Grok CLI signs in with.
// Its access token calls the Grok CLI's chat proxy, which serves the
// subscription's models; api.x.ai bills pay-as-you-go API keys instead.
package grok

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

const (
	issuer = "https://auth.x.ai"
	// ClientID is the Grok CLI's public OAuth client.
	ClientID   = "b1a00492-073a-47ea-816f-4c329264a828"
	scope      = "openid profile email offline_access grok-cli:access api:access"
	deviceURL  = issuer + "/oauth2/device/code"
	discovery  = issuer + "/.well-known/openid-configuration"
	deviceType = "urn:ietf:params:oauth:grant-type:device_code"
	timeout    = 20 * time.Second
)

var errUnreachable = errors.New("xAI's sign-in service is unreachable")

type attempt struct {
	device   string
	interval time.Duration
	next     time.Time
	expires  time.Time
}

type key struct{ owner, provider uuid.UUID }

// Flow holds device authorizations in progress. One must complete on the
// weir replica that started it.
type Flow struct {
	mu      sync.Mutex
	pending map[key]attempt
	token   string // the token endpoint, from discovery
}

func (f *Flow) post(ctx context.Context, client *http.Client, endpoint string, form url.Values) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	form.Set("client_id", ClientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, errUnreachable
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, body, err
}

// tokenEndpoint discovers the token endpoint once, pinned to an xAI host
// so that a tampered discovery cannot receive refresh tokens.
func (f *Flow) tokenEndpoint(ctx context.Context, client *http.Client) (string, error) {
	f.mu.Lock()
	t := f.token
	f.mu.Unlock()
	if t != "" {
		return t, nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discovery, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", errUnreachable
	}
	defer resp.Body.Close()
	var d struct {
		Token string `json:"token_endpoint"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(body, &d) != nil || !xaiURL(d.Token) {
		return "", errors.New("xAI's sign-in discovery failed")
	}
	f.mu.Lock()
	f.token = d.Token
	f.mu.Unlock()
	return d.Token, nil
}

func xaiURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "x.ai" || strings.HasSuffix(h, ".x.ai")
}

// Begin starts a device authorization for a member and provider through
// client, the provider's, so that a proxied provider signs in from its
// own egress. A new start replaces the member's earlier one.
func (f *Flow) Begin(ctx context.Context, client *http.Client, owner, provider uuid.UUID) (upstream.DeviceAuthorization, error) {
	status, body, err := f.post(ctx, client, deviceURL, url.Values{"scope": {scope}})
	if err != nil {
		return upstream.DeviceAuthorization{}, domain.Invalid("oauth", err.Error())
	}
	var d struct {
		upstream.DeviceAuthorization
		Code string `json:"device_code"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &d) != nil || d.Code == "" || d.UserCode == "" || d.VerificationURI == "" || d.ExpiresIn <= 0 {
		return upstream.DeviceAuthorization{}, domain.Invalid("oauth", "xAI refused to start a device sign-in")
	}
	if d.URL == "" {
		d.URL = d.VerificationURI
	}
	// The member's browser opens it: no other scheme, such as javascript.
	for _, s := range []string{d.URL, d.VerificationURI} {
		if u, err := url.Parse(s); err != nil || u.Scheme != "https" || u.Host == "" {
			return upstream.DeviceAuthorization{}, domain.Invalid("oauth", "xAI's sign-in address is not an https URL")
		}
	}
	d.Interval = max(d.Interval, 1)
	now := time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil {
		f.pending = map[key]attempt{}
	}
	for k, a := range f.pending {
		if !now.Before(a.expires) {
			delete(f.pending, k)
		}
	}
	if len(f.pending) >= 128 {
		return upstream.DeviceAuthorization{}, domain.Invalid("oauth", "too many active sign-ins")
	}
	iv := time.Duration(d.Interval) * time.Second
	f.pending[key{owner, provider}] = attempt{d.Code, iv, now, now.Add(time.Duration(d.ExpiresIn) * time.Second)}
	return d.DeviceAuthorization, nil
}

type tokenResponse struct {
	IDToken  string `json:"id_token"`
	Access   string `json:"access_token"`
	Refresh  string `json:"refresh_token"`
	Lifetime int64  `json:"expires_in"`
	Error    string `json:"error"`
}

// Complete asks xAI once whether the member approved their device
// authorization: the grant when they have, [upstream.ErrAuthorizationPending] while they have
// not or xAI does not answer, since asking again may still succeed.
func (f *Flow) Complete(ctx context.Context, client *http.Client, owner, provider uuid.UUID) (upstream.OAuthGrant, error) {
	k := key{owner, provider}
	f.mu.Lock()
	a, ok := f.pending[k]
	now := time.Now()
	if ok && !now.Before(a.expires) {
		delete(f.pending, k)
		ok = false
	}
	f.mu.Unlock()
	if !ok {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "no device sign-in in progress, or it expired; start again")
	}
	if now.Before(a.next) {
		return upstream.OAuthGrant{}, upstream.ErrAuthorizationPending
	}
	endpoint, err := f.tokenEndpoint(ctx, client)
	if errors.Is(err, errUnreachable) {
		return upstream.OAuthGrant{}, upstream.ErrAuthorizationPending
	}
	if err != nil {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", err.Error())
	}
	status, body, err := f.post(ctx, client, endpoint, url.Values{"grant_type": {deviceType}, "device_code": {a.device}})
	if errors.Is(err, errUnreachable) || err == nil && status >= http.StatusInternalServerError {
		return upstream.OAuthGrant{}, upstream.ErrAuthorizationPending
	}
	if err != nil {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", err.Error())
	}
	var t tokenResponse
	_ = json.Unmarshal(body, &t)
	if status != http.StatusOK {
		switch t.Error {
		case "authorization_pending", "slow_down":
			f.mu.Lock()
			if t.Error == "slow_down" {
				a.interval += 5 * time.Second
			}
			a.next = time.Now().Add(a.interval)
			f.pending[k] = a
			f.mu.Unlock()
			return upstream.OAuthGrant{}, upstream.ErrAuthorizationPending
		}
		f.mu.Lock()
		delete(f.pending, k)
		f.mu.Unlock()
		if t.Error == "access_denied" {
			return upstream.OAuthGrant{}, domain.Invalid("oauth", "the Grok sign-in was declined")
		}
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "xAI could not complete the sign-in; start again")
	}
	f.mu.Lock()
	delete(f.pending, k)
	f.mu.Unlock()
	if t.Access == "" || t.Refresh == "" {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "xAI granted no refreshable access; start again")
	}
	return upstream.OAuthGrant{Preset: upstream.PresetGrok, Owner: owner, ClientID: ClientID, Subject: subject(t),
		Access: t.Access, Refresh: t.Refresh, Expires: expires(t)}, nil
}

// subject names the xAI account: the subject of the ID token, or of the
// access token. Both come straight from xAI's token endpoint over TLS, so
// they are read without verifying their signatures.
func subject(t tokenResponse) string {
	for _, tok := range []string{t.IDToken, t.Access} {
		if c := claims(tok); c.Subject != "" {
			return c.Subject
		}
	}
	return "grok"
}

type jwtClaims struct {
	Subject string `json:"sub"`
	Expiry  int64  `json:"exp"`
}

func claims(token string) jwtClaims {
	var c jwtClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return c
	}
	if data, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

// expires is when the access token lapses: expires_in, else the token's
// own expiry, else an hour; at most a day.
func expires(t tokenResponse) time.Time {
	now := time.Now()
	switch {
	case t.Lifetime > 0:
		return now.Add(time.Duration(min(t.Lifetime, 86400)) * time.Second)
	case claims(t.Access).Expiry > now.Unix():
		return time.Unix(min(claims(t.Access).Expiry, now.Unix()+86400), 0)
	default:
		return now.Add(time.Hour)
	}
}

// Refresh exchanges a grant's refresh token through client, the
// provider's. xAI rotates the refresh token on every refresh. A refresh
// token xAI refuses fails with an [upstream.CredentialError], so the
// credential is turned off until the account is linked again.
func (f *Flow) Refresh(ctx context.Context, client *http.Client, g upstream.OAuthGrant) (upstream.OAuthGrant, error) {
	endpoint, err := f.tokenEndpoint(ctx, client)
	if err != nil {
		return g, err
	}
	status, body, err := f.post(ctx, client, endpoint, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.Refresh}})
	if err != nil {
		return g, err
	}
	var t tokenResponse
	if json.Unmarshal(body, &t) != nil {
		return g, errors.New("invalid xAI token response")
	}
	if status != http.StatusOK || t.Access == "" {
		if status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden {
			return g, &upstream.CredentialError{Err: errors.New("xAI refused to refresh the Grok sign-in (" + t.Error + "); link the account again")}
		}
		return g, errors.New("xAI's token service failed")
	}
	g.Access, g.Expires = t.Access, expires(t)
	if t.Refresh != "" {
		g.Refresh = t.Refresh
	}
	return g, nil
}
