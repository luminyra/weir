// Package claude connects Claude Platform OAuth linked billing accounts.
package claude

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	host     = "https://auth.claude.com"
	issuer   = "https://identity.anthropic.com/users"
	callback = "http://127.0.0.1:1456/claude/callback"
)

type attempt struct {
	owner, provider uuid.UUID
	verifier        string
	expires         time.Time
}

type Flow struct {
	id, secret string
	client     *http.Client
	mu         sync.Mutex
	pending    map[string]attempt
}

func New(id, secret string) *Flow {
	return &Flow{id: id, secret: secret, pending: make(map[string]attempt), client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (f *Flow) post(ctx context.Context, path string, form url.Values, out any) error {
	form.Set("client_id", f.id)
	form.Set("client_secret", f.secret)
	req, err := http.NewRequestWithContext(ctx, "POST", host+"/v1/oauth/"+path, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.client.Do(req)
	failed := domain.Invalid("oauth", "Claude OAuth failed at "+path+"; check the app configuration and authorization")
	if err != nil {
		return failed
	}
	defer resp.Body.Close()
	if refused(resp.StatusCode) {
		return &refusedError{failed}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(data) > 65536 || resp.StatusCode/100 != 2 || json.Unmarshal(data, out) != nil {
		return failed
	}
	return nil
}

// refusedError is a request Claude's OAuth server rejected rather than
// failed to answer; it reads as the error it holds.
type refusedError struct{ error }

func (e *refusedError) Unwrap() error { return e.error }

// refused reports whether an OAuth endpoint's status rejects the request
// itself, as invalid_grant (400) or a revoked client (401, 403) do.
func refused(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden
}

func (f *Flow) Begin(ctx context.Context, owner, provider uuid.UUID, profile string) (string, error) {
	if !strings.HasPrefix(profile, "uprof_") || len(profile) <= 6 || len(profile) > 128 {
		return "", domain.Invalid("profile", "enter a Claude user profile ID")
	}
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	hash := sha256.Sum256([]byte(verifier))
	var par struct {
		URI      string `json:"request_uri"`
		Lifetime int    `json:"expires_in"`
	}
	err := f.post(ctx, "par", url.Values{
		"response_type": {"code"}, "redirect_uri": {callback}, "scope": {"billing:attribution offline_access"},
		"connection_type": {"organization_shared"}, "connection_auth_target": {"platform"},
		"user_profile_id": {profile}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"},
	}, &par)
	if err != nil {
		return "", err
	}
	if par.URI == "" || par.Lifetime <= 0 {
		return "", domain.Invalid("oauth", "invalid Claude authorization response")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for k, a := range f.pending {
		if !now.Before(a.expires) || a.owner == owner && a.provider == provider {
			delete(f.pending, k)
		}
	}
	if len(f.pending) >= 128 {
		return "", domain.Invalid("oauth", "too many active authorizations")
	}
	f.pending[state] = attempt{owner, provider, verifier, now.Add(time.Duration(min(par.Lifetime, 600)) * time.Second)}
	return host + "/oauth/authorize?" + url.Values{"client_id": {f.id}, "request_uri": {par.URI}}.Encode(), nil
}

func (f *Flow) Complete(ctx context.Context, owner, provider uuid.UUID, input string) (upstream.OAuthGrant, error) {
	var empty upstream.OAuthGrant
	invalid := domain.Invalid("callback", "invalid or expired Claude callback; start again")
	base, raw, ok := strings.Cut(strings.TrimSpace(input), "?")
	q, err := url.ParseQuery(raw)
	if !ok || base != callback || strings.Contains(raw, "#") || err != nil || len(q["state"]) != 1 || len(q["iss"]) != 1 || q.Get("iss") != issuer {
		return empty, invalid
	}
	if !q.Has("error") && (len(q["code"]) != 1 || q.Get("code") == "") {
		return empty, invalid
	}
	state := q.Get("state")
	f.mu.Lock()
	a, ok := f.pending[state]
	ok = ok && a.owner == owner && a.provider == provider && time.Now().Before(a.expires)
	if ok {
		delete(f.pending, state)
	}
	f.mu.Unlock()
	if !ok || q.Has("error") {
		return empty, invalid
	}
	return f.exchange(ctx, upstream.OAuthGrant{Preset: upstream.PresetClaude, Owner: owner, ClientID: f.id}, url.Values{"grant_type": {"authorization_code"}, "redirect_uri": {callback}, "code": {q.Get("code")}, "code_verifier": {a.verifier}})
}

// Refresh exchanges a grant's refresh token. A grant of another client, or
// a refresh token Claude rejects, fails with an [upstream.CredentialError],
// so the credential is turned off until the organization is linked again.
func (f *Flow) Refresh(ctx context.Context, g upstream.OAuthGrant) (upstream.OAuthGrant, error) {
	if g.ProviderPreset() != upstream.PresetClaude || g.ClientID != f.id || g.Refresh == "" {
		return upstream.OAuthGrant{}, &upstream.CredentialError{Err: domain.Invalid("oauth", "link this Claude organization again")}
	}
	g, err := f.exchange(ctx, g, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.Refresh}})
	if _, ok := errors.AsType[*refusedError](err); ok {
		return g, &upstream.CredentialError{Err: errors.New("the Claude OAuth server refused to refresh the organization's sign-in; link it again")}
	}
	return g, err
}

func (f *Flow) exchange(ctx context.Context, g upstream.OAuthGrant, form url.Values) (upstream.OAuthGrant, error) {
	var res struct {
		Access     string `json:"access_token"`
		Refresh    string `json:"refresh_token"`
		Scope      string `json:"scope"`
		Type       string `json:"token_type"`
		Connection string `json:"connection_id"`
		Lifetime   int    `json:"expires_in"`
	}
	if err := f.post(ctx, "token", form, &res); err != nil {
		return upstream.OAuthGrant{}, err
	}
	if g.Subject == "" {
		g.Subject = res.Connection
	}
	if g.Subject == "" || res.Connection != "" && res.Connection != g.Subject || res.Scope != "workspace:inference" || !strings.EqualFold(res.Type, "Bearer") || res.Access == "" || res.Refresh == "" || res.Lifetime <= 0 || res.Lifetime > 3600 {
		return upstream.OAuthGrant{}, domain.Invalid("oauth", "Claude did not grant offline inference access")
	}
	g.Access, g.Refresh, g.Expires = res.Access, res.Refresh, time.Now().Add(time.Duration(res.Lifetime)*time.Second)
	return g, nil
}
