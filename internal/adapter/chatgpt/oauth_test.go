package chatgpt

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/domain/upstream"
)

type oauthTransport func(*http.Request) (*http.Response, error)

func (f oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBrowserAuthorization(t *testing.T) {
	var f Flow
	owner, provider := uuid.NewV4(), uuid.NewV4()
	authURL, err := f.Begin(owner, provider)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "auth.openai.com" || q.Get("redirect_uri") != callback || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected OAuth parameters: %s", authURL)
	}
	pasted := callback + "?state=" + q.Get("state") + "&code=example-code&client_id=oaiapp_test"
	if _, err := f.Complete(t.Context(), uuid.NewV4(), provider, pasted); err == nil {
		t.Fatal("another member redeemed the callback")
	}
	if _, err := f.Complete(t.Context(), owner, provider, strings.Replace(pasted, "127.0.0.1", "example.com", 1)); err == nil {
		t.Fatal("an unregistered callback was accepted")
	}
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	claims := fmt.Sprintf(`{"iss":%q,"sub":"account","aud":"oaiapp_test","exp":%d,"nonce":%q}`, issuer, time.Now().Add(time.Hour).Unix(), q.Get("nonce"))
	unsigned := encode([]byte(`{"alg":"RS256","kid":"test"}`)) + "." + encode([]byte(claims))
	sum := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	token := unsigned + "." + encode(signature)
	previousClient, previousKeys := client, keys
	t.Cleanup(func() { client, keys = previousClient, previousKeys })
	keys = seal.StaticKeys(map[string]any{"test": &priv.PublicKey})
	var redeemed int
	client = &http.Client{Transport: oauthTransport(func(req *http.Request) (*http.Response, error) {
		redeemed++
		if err := req.ParseForm(); err != nil {
			return nil, err
		}
		pkce := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
		if req.URL.Host != "auth.openai.com" || req.Form.Get("redirect_uri") != callback ||
			req.Form.Get("resource") != resource || req.Form.Get("client_id") != "oaiapp_test" ||
			encode(pkce[:]) != q.Get("code_challenge") {
			t.Error("token exchange did not match authorization")
		}
		body := fmt.Sprintf(`{"id_token":%q,"access_token":"access","refresh_token":"refresh","scope":%q,"expires_in":3600}`, token, scope)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	grant, err := f.Complete(t.Context(), owner, provider, pasted)
	if err != nil || grant.Owner != owner || grant.Subject != "account" || grant.Access != "access" {
		t.Fatalf("expected a verified account: %v", err)
	}
	if _, err := f.Complete(t.Context(), owner, provider, pasted); err == nil || redeemed != 1 {
		t.Fatal("callback could be replayed")
	}
}

func TestRefreshRefused(t *testing.T) {
	previous := client
	t.Cleanup(func() { client = previous })
	grant := upstream.OAuthGrant{ClientID: "oaiapp_test", Refresh: "r"}
	for status, credential := range map[int]bool{400: true, 401: true, 403: true, 500: false, 429: false} {
		client = &http.Client{Transport: oauthTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`))}, nil
		})}
		_, err := Refresh(t.Context(), grant)
		if _, ok := errors.AsType[*upstream.CredentialError](err); err == nil || ok != credential {
			t.Errorf("status %d: %v, credential error %v", status, err, ok)
		}
	}
	client = &http.Client{Transport: oauthTransport(func(*http.Request) (*http.Response, error) {
		body := `{"access_token":"a","scope":"openid","expires_in":3600}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if _, err := Refresh(t.Context(), grant); err == nil {
		t.Error("accepted a grant without plan usage")
	} else if _, ok := errors.AsType[*upstream.CredentialError](err); !ok {
		t.Errorf("grant without plan usage: %v", err)
	}
}
