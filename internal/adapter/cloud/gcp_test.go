package cloud

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func serviceAccount(t *testing.T, tokenURI string, pkcs1 bool) ([]byte, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var der []byte
	typ := "PRIVATE KEY"
	if pkcs1 {
		der, typ = x509.MarshalPKCS1PrivateKey(key), "RSA PRIVATE KEY"
	} else if der, err = x509.MarshalPKCS8PrivateKey(key); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "proj", "private_key_id": "abc123",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})),
		"client_email": "weir@proj.iam.gserviceaccount.com", "token_uri": tokenURI,
	})
	return data, key
}

func TestTokenSource(t *testing.T) {
	var calls atomic.Int32
	var key *rsa.PrivateKey
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			w.WriteHeader(400)
			return
		}
		parts := strings.Split(r.Form.Get("assertion"), ".")
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"bad signature"}`))
			return
		}
		header, _ := base64.RawURLEncoding.DecodeString(parts[0])
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var h, c map[string]any
		_ = json.Unmarshal(header, &h)
		_ = json.Unmarshal(claims, &c)
		if h["alg"] != "RS256" || h["kid"] != "abc123" || c["iss"] != "weir@proj.iam.gserviceaccount.com" || c["aud"] != srvURL || c["scope"] != GoogleScope {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_request"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"ya29.token","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer srv.Close()
	srvURL = srv.URL
	data, k := serviceAccount(t, srv.URL, false)
	key = k
	sa, err := ParseServiceAccount(data)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := NewTokenSource(sa, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ts.now = func() time.Time { return now }
	for range 3 {
		if tok, err := ts.Token(t.Context()); err != nil || tok != "ya29.token" {
			t.Fatalf("%q %v", tok, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("token fetched %d times", calls.Load())
	}
	now = now.Add(56 * time.Minute) // within five minutes of expiry
	if _, err := ts.Token(t.Context()); err != nil || calls.Load() != 2 {
		t.Errorf("not refreshed: %v %d", err, calls.Load())
	}

	// A key the endpoint does not know is refused with its message.
	other, _ := serviceAccount(t, srv.URL, true)
	sa2, _ := ParseServiceAccount(other)
	ts2, err := NewTokenSource(sa2, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts2.Token(t.Context())
	var te *TokenError
	if !errors.As(err, &te) || te.Status != 401 || !strings.Contains(err.Error(), "bad signature") {
		t.Errorf("refused: %v", err)
	}
}

func TestServiceAccountErrors(t *testing.T) {
	for _, bad := range []string{`nope`, `{"type":"authorized_user"}`, `{"type":"service_account","client_email":"a"}`} {
		if _, err := ParseServiceAccount([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	sa, err := ParseServiceAccount([]byte(`{"type":"service_account","client_email":"a@b","private_key":"x"}`))
	if err != nil || sa.TokenURI != defaultTokenURI {
		t.Fatalf("%+v %v", sa, err)
	}
	if _, err := NewTokenSource(sa, nil); err == nil {
		t.Error("non-PEM key accepted")
	}
	sa.PrivateKey = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("junk")}))
	if _, err := NewTokenSource(sa, nil); err == nil {
		t.Error("junk key accepted")
	}
	if keyID("has space") != "" || keyID(strings.Repeat("a", 200)) != "" || keyID("ok-1") != "ok-1" {
		t.Error("key IDs")
	}
	// The token endpoint down.
	sa.TokenURI = "http://127.0.0.1:1/token"
	data, _ := serviceAccount(t, sa.TokenURI, false)
	sa, _ = ParseServiceAccount(data)
	ts, _ := NewTokenSource(sa, nil)
	if _, err := ts.Token(t.Context()); err == nil {
		t.Error("unreachable endpoint gave a token")
	}
}

func TestCancelRefreshWaiter(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte("{\"access_token\":\"ok\"}"))
	}))
	defer srv.Close()
	data, _ := serviceAccount(t, srv.URL, false)
	sa, _ := ParseServiceAccount(data)
	ts, err := NewTokenSource(sa, nil)
	if err != nil {
		t.Fatal(err)
	}
	go ts.Token(t.Context())
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() { _, err := ts.Token(ctx); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(time.Second):
		t.Error("waiter blocked")
	}
	close(release)
}
