package grok

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func respond(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func jwt(claims string) string {
	return "h." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".s"
}

func TestDeviceFlow(t *testing.T) {
	var f Flow
	owner, provider := uuid.NewV4(), uuid.NewV4()
	polls := 0
	refresh := ""
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "auth.x.ai" {
			t.Fatalf("request to %s", r.URL.Host)
		}
		if r.Method == http.MethodGet {
			return respond(200, `{"token_endpoint":"https://auth.x.ai/oauth2/token"}`), nil
		}
		if r.FormValue("client_id") != ClientID {
			t.Fatal("wrong client")
		}
		switch r.URL.Path {
		case "/oauth2/device/code":
			if !strings.Contains(r.FormValue("scope"), "grok-cli:access") {
				t.Fatal("missing scope")
			}
			return respond(200, `{"device_code":"D","user_code":"XAI-1","verification_uri":"https://accounts.x.ai/device","verification_uri_complete":"https://accounts.x.ai/device?user_code=XAI-1","expires_in":600,"interval":0}`), nil
		case "/oauth2/token":
			switch r.FormValue("grant_type") {
			case deviceType:
				polls++
				if r.FormValue("device_code") != "D" {
					t.Fatal("wrong device code")
				}
				if polls == 1 {
					return respond(400, `{"error":"authorization_pending"}`), nil
				}
				return respond(200, `{"access_token":"`+jwt(`{"sub":"u1"}`)+`","refresh_token":"R1","expires_in":21600}`), nil
			case "refresh_token":
				refresh = r.FormValue("refresh_token")
				if refresh == "dead" {
					return respond(400, `{"error":"invalid_grant"}`), nil
				}
				return respond(200, `{"access_token":"A2","refresh_token":"R2","expires_in":21600}`), nil
			}
		}
		t.Fatalf("unexpected %s %s", r.Method, r.URL)
		return nil, nil
	})}
	ctx := context.Background()
	if _, err := f.Complete(ctx, client, owner, provider); err == nil || errors.Is(err, upstream.ErrAuthorizationPending) {
		t.Fatal("completing an unstarted sign-in must fail")
	}
	d, err := f.Begin(ctx, client, owner, provider)
	if err != nil || d.UserCode != "XAI-1" || !strings.Contains(d.URL, "user_code=XAI-1") || d.Interval != 1 {
		t.Fatalf("begin: %+v %v", d, err)
	}
	// The member has not approved yet.
	f.pending[key{owner, provider}] = func() attempt { a := f.pending[key{owner, provider}]; a.interval = 0; return a }()
	if _, err := f.Complete(ctx, client, owner, provider); !errors.Is(err, upstream.ErrAuthorizationPending) {
		t.Fatalf("want pending, got %v", err)
	}
	// Another member cannot complete it.
	if _, err := f.Complete(ctx, client, uuid.NewV4(), provider); err == nil {
		t.Fatal("another member completed the sign-in")
	}
	g, err := f.Complete(ctx, client, owner, provider)
	if err != nil || g.Preset != upstream.PresetGrok || g.Subject != "u1" || g.Refresh != "R1" || g.Owner != owner {
		t.Fatalf("complete: %+v %v", g, err)
	}
	if _, ok := upstream.ParseOAuthGrant(mustJSON(t, g)); !ok {
		t.Fatal("the grant does not parse back")
	}
	if _, err := f.Complete(ctx, client, owner, provider); err == nil {
		t.Fatal("a sign-in completed twice")
	}
	g, err = f.Refresh(ctx, client, g)
	if err != nil || refresh != "R1" || g.Access != "A2" || g.Refresh != "R2" {
		t.Fatalf("refresh: %+v %v", g, err)
	}
	g.Refresh = "dead"
	if _, err := f.Refresh(ctx, client, g); !isCredentialError(err) {
		t.Fatalf("a refused refresh must be a credential error, got %v", err)
	}
}

func isCredentialError(err error) bool {
	_, ok := errors.AsType[*upstream.CredentialError](err)
	return ok
}

func TestDiscoveryPinned(t *testing.T) {
	var f Flow
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return respond(200, `{"token_endpoint":"https://evil.example/token"}`), nil
	})}
	if _, err := f.tokenEndpoint(context.Background(), client); err == nil {
		t.Fatal("a token endpoint off xAI was accepted")
	}
	for s, ok := range map[string]bool{"https://auth.x.ai/t": true, "https://x.ai/t": true, "http://auth.x.ai/t": false, "https://x.ai.evil.com/t": false, "https://auth.x.ai:8443/t": false} {
		if xaiURL(s) != ok {
			t.Errorf("xaiURL(%q) != %v", s, ok)
		}
	}
}

func mustJSON(t *testing.T, g upstream.OAuthGrant) string {
	t.Helper()
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The browser of the member opens the address: only an https one will do.
func TestDeviceAddress(t *testing.T) {
	for _, body := range []string{
		`"verification_uri":"https://accounts.x.ai/device","verification_uri_complete":"javascript:alert(1)"`,
		`"verification_uri":"http://accounts.x.ai/device"`,
	} {
		client := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
			return respond(200, `{"device_code":"D","user_code":"X",`+body+`,"expires_in":600}`), nil
		})}
		var f Flow
		if d, err := f.Begin(t.Context(), client, uuid.NewV4(), uuid.NewV4()); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %+v %v", body, d, err)
		}
	}
}

// A sign-in outlives questions that xAI does not answer.
func TestDeviceFlowSurvivesOutages(t *testing.T) {
	asked := 0
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/oauth2/device/code" {
			return respond(200, `{"device_code":"D","user_code":"X","verification_uri":"https://accounts.x.ai/device","expires_in":600}`), nil
		}
		asked++
		switch asked {
		case 1, 3:
			return nil, errors.New("connection reset")
		case 2:
			return respond(200, `{"token_endpoint":"https://auth.x.ai/oauth2/token"}`), nil
		case 4:
			return respond(502, `bad gateway`), nil
		}
		return respond(200, `{"access_token":"`+jwt(`{"sub":"u1"}`)+`","refresh_token":"R1"}`), nil
	})}
	var f Flow
	owner, provider := uuid.NewV4(), uuid.NewV4()
	if _, err := f.Begin(t.Context(), client, owner, provider); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := f.Complete(t.Context(), client, owner, provider); !errors.Is(err, upstream.ErrAuthorizationPending) {
			t.Fatalf("question %d: %v", i, err)
		}
	}
	if g, err := f.Complete(t.Context(), client, owner, provider); err != nil || g.Subject != "u1" {
		t.Errorf("%+v %v", g, err)
	}
}
