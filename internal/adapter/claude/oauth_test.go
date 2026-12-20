package claude

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain/upstream"
)

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func TestLinkedBilling(t *testing.T) {
	f := New("clid_test", "secret")
	owner, provider := uuid.NewV4(), uuid.NewV4()
	var state, challenge string
	f.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "auth.claude.com" || r.Method != "POST" || r.FormValue("client_secret") != "secret" || r.FormValue("client_id") != "clid_test" {
			t.Fatal("wrong client authentication")
		}
		var body string
		switch r.URL.Path {
		case "/v1/oauth/par":
			state, challenge = r.FormValue("state"), r.FormValue("code_challenge")
			if state == "" || r.FormValue("user_profile_id") != "uprof_test" || r.FormValue("scope") != "billing:attribution offline_access" {
				t.Fatal("bad authorization parameters")
			}
			body = `{"request_uri":"urn:test","expires_in":600}`
		case "/v1/oauth/token":
			if r.FormValue("grant_type") == "authorization_code" {
				sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
				if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.FormValue("code") != "test" {
					t.Fatal("invalid PKCE exchange")
				}
				body = `{"connection_id":"ocon_1","access_token":"A","refresh_token":"B","expires_in":3600,"scope":"workspace:inference","token_type":"Bearer"}`
			} else {
				if r.FormValue("refresh_token") != "B" || r.FormValue("scope") != "" {
					t.Fatal("incorrect refresh")
				}
				body = `{"access_token":"C","refresh_token":"D","expires_in":3600,"scope":"workspace:inference","token_type":"Bearer"}`
			}
		default:
			t.Fatal("unexpected endpoint")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ctx := t.Context()
	link, err := f.Begin(ctx, owner, provider, "uprof_test")
	if err != nil || !strings.HasPrefix(link, host+"/oauth/authorize?") || strings.Contains(link, "secret") {
		t.Fatal("incorrect approval link", err)
	}
	cb := callback + "?" + url.Values{"state": {state}, "iss": {issuer}, "code": {"test"}}.Encode()
	for _, bad := range []string{cb + "&code=other", strings.Replace(cb, "127.0.0.1", "example.com", 1), strings.Replace(cb, "anthropic", "other", 1)} {
		if _, err := f.Complete(ctx, owner, provider, bad); err == nil {
			t.Fatal("accepted malformed callback")
		}
	}
	if _, err := f.Complete(ctx, provider, owner, cb); err == nil {
		t.Fatal("accepted another member's callback")
	}
	g, err := f.Complete(ctx, owner, provider, cb)
	if err != nil || g.Access != "A" || g.Subject != "ocon_1" || g.Owner != owner {
		t.Fatal("exchange failed", err)
	}
	if _, err := f.Complete(ctx, owner, provider, cb); err == nil {
		t.Fatal("callback reused")
	}
	g, err = f.Refresh(ctx, g)
	if err != nil || g.Access != "C" || g.Refresh != "D" || g.Subject != "ocon_1" {
		t.Fatal("refresh failed", err)
	}
}

func TestRefreshRefused(t *testing.T) {
	f := New("clid_test", "secret")
	grant := upstream.OAuthGrant{Preset: upstream.PresetClaude, ClientID: "clid_test", Subject: "ocon_1", Refresh: "B"}
	for status, credential := range map[int]bool{400: true, 401: true, 403: true, 500: false, 429: false} {
		f.client.Transport = transport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`))}, nil
		})
		_, err := f.Refresh(t.Context(), grant)
		if _, ok := errors.AsType[*upstream.CredentialError](err); err == nil || ok != credential {
			t.Errorf("status %d: %v, credential error %v", status, err, ok)
		}
	}
	other := grant
	other.ClientID = "clid_other"
	if _, err := f.Refresh(t.Context(), other); err == nil {
		t.Error("refreshed another client's grant")
	} else if _, ok := errors.AsType[*upstream.CredentialError](err); !ok {
		t.Errorf("another client's grant: %v", err)
	}
}
