package ward

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/nats-io/nats.go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/luminyra/weir/internal/domain/access"
)

func TestVerifier(t *testing.T) {
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/jwks.json", ring.Handler(time.Minute))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: server.URL + "/", Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(wardsdk.VerifierConfig{Issuer: server.URL + "/", Apps: []string{"tools"}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Issuer() != server.URL {
		t.Errorf("issuer %q", v.Issuer())
	}
	sign := func(sub, app string, extra map[string]any) string {
		token, err := signer.Sign(t.Context(), seal.Token{Subject: sub, Audience: []string{app}, Extra: extra})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	id, err := v.Verify(t.Context(), sign("u-1", "tools", map[string]any{"email": "ann@example.com", "roles": []string{"weir.admin"}, "org_id": "org-1", "org_roles": "owner"}))
	if err != nil {
		t.Fatal(err)
	}
	if id.UserID != "u-1" || id.AppID != "tools" || id.Email != "ann@example.com" || id.Name != "ann@example.com" || !id.HasRole("weir.admin") || id.OrganizationID != "org-1" {
		t.Errorf("identity %+v", id)
	}
	if id, err := v.Verify(t.Context(), sign("u-2", "tools", nil)); err != nil || id.Name != "u-2" {
		t.Errorf("bare identity %+v, %v", id, err)
	}
	if _, err := v.Verify(t.Context(), sign("u-1", "other", nil)); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("another app's token: %v", err)
	}
	server.Close()
	other, _ := NewVerifier(wardsdk.VerifierConfig{Issuer: server.URL, Apps: []string{"tools"}})
	if _, err := other.Verify(t.Context(), sign("u-1", "tools", nil)); !errors.Is(err, ErrUnavailable) {
		t.Errorf("keys unavailable: %v", err)
	}
}

func TestVerifierJWKSURL(t *testing.T) {
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	// ward's keys at an address of its own, such as inside the cluster,
	// while the tokens name its public URL, which does not answer.
	mux := http.NewServeMux()
	mux.Handle("GET /internal/keys", ring.Handler(time.Minute))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	const issuer = "https://ward.invalid"
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(t.Context(), seal.Token{Subject: "u-1", Audience: []string{"tools"}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(wardsdk.VerifierConfig{Issuer: issuer, Apps: []string{"tools"}, JWKSURL: server.URL + "/internal/keys"})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := v.Verify(t.Context(), token); err != nil || id.UserID != "u-1" || v.Issuer() != issuer {
		t.Errorf("identity %+v, %v", id, err)
	}
}

type users struct {
	userv1.UnimplementedUserServiceServer
}

func (users) GetUser(ctx context.Context, _ *userv1.GetUserRequest) (*userv1.User, error) {
	switch auth := strings.Join(metadataOf(ctx), ""); auth {
	case "Bearer sk_good":
		return nil, status.Error(codes.NotFound, "no such user")
	case "Bearer sk_odd":
		return &userv1.User{}, nil
	case "Bearer sk_down":
		return nil, status.Error(codes.Unavailable, "down")
	}
	return nil, status.Error(codes.Unauthenticated, "bad key")
}

func TestDirectory(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	userv1.RegisterUserServiceServer(server, users{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	d, err := Dial("https://ward.test/", wardsdk.ClientConfig{Address: listener.Addr().String(), Insecure: true,
		SecretKeys: map[string]string{"good": "sk_good", "bad": "sk_bad", "odd": "sk_odd", "down": "sk_down"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	if err := d.VerifyApp(ctx, "https://ward.test", "good"); err != nil {
		t.Errorf("good app: %v", err)
	}
	for _, c := range []struct{ issuer, app string }{{"https://other.test", "good"}, {"https://ward.test", "missing"}, {"https://ward.test", "bad"}, {"https://ward.test", "odd"}} {
		if err := d.VerifyApp(ctx, c.issuer, c.app); !errors.Is(err, ErrUnknownApp) {
			t.Errorf("%s %s: %v", c.issuer, c.app, err)
		}
	}
	if err := d.VerifyApp(ctx, "https://ward.test", "down"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("down: %v", err)
	}
}

type sink struct{ got []access.ExternalUser }

func (s *sink) UserChanged(_ context.Context, u access.ExternalUser) error {
	s.got = append(s.got, u)
	return nil
}

func TestWebhook(t *testing.T) {
	secret := hail.NewSecret()
	s := &sink{}
	h, err := Webhook(WebhookConfig{Secrets: []string{secret.Encode()}}, s, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{
		`{"type":"user.updated","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{"userId":"u-1","email":"ann@example.com","username":"ann","disabled":true}}}`,
		`{"type":"user.deleted","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{"userId":"u-2","email":"bo@example.com"}}}`,
		`{"type":"user.created","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{}}}`,
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward", strings.NewReader(body))
		at, id := time.Now(), "msg_"+strconv.Itoa(i)
		req.Header.Set("Webhook-Id", id)
		req.Header.Set("Webhook-Timestamp", strconv.FormatInt(at.Unix(), 10))
		req.Header.Set("Webhook-Signature", hail.Sign(id, at, []byte(body), secret))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code >= 300 {
			t.Fatalf("webhook %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	want := []access.ExternalUser{
		{AppID: "tools", UserID: "u-1", Email: "ann@example.com", Name: "ann", Disabled: true},
		{AppID: "tools", UserID: "u-2", Email: "bo@example.com", Name: "bo@example.com", Deleted: true},
	}
	if len(s.got) != len(want) || s.got[0] != want[0] || s.got[1] != want[1] {
		t.Errorf("got %+v", s.got)
	}
}

func TestConsumerStopsWithoutStream(t *testing.T) {
	c := NewConsumer(EventsConfig{URL: "nats://127.0.0.1:1", Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "weir"}, &sink{}, slog.New(slog.DiscardHandler))
	c.retry = time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

// A consumer that stops, such as when NATS refuses the credentials, starts
// over on a new connection; an error would end the gateway.
func TestConsumerStartsOver(t *testing.T) {
	c := NewConsumer(EventsConfig{URL: "nats://127.0.0.1:1"}, &sink{}, slog.New(slog.DiscardHandler))
	c.retry = time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conns := map[*nats.Conn]bool{}
	c.session = func(ctx context.Context, nc *nats.Conn) error {
		conns[nc] = true
		if len(conns) < 3 {
			return errors.New("nats: connection closed")
		}
		cancel()
		return nil
	}
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(conns) != 3 {
		t.Fatalf("%d sessions", len(conns))
	}
	for nc := range conns {
		if !nc.IsClosed() {
			t.Error("a connection was left open")
		}
	}
}

func TestConsumerRefusesBadConfig(t *testing.T) {
	c := NewConsumer(EventsConfig{URL: "nats://127.0.0.1:1", CredsFile: t.TempDir() + "/missing"}, &sink{}, slog.New(slog.DiscardHandler))
	if err := c.Run(t.Context()); err == nil {
		t.Fatal("missing credentials accepted")
	}
}

func metadataOf(ctx context.Context) []string {
	md, _ := metadata.FromIncomingContext(ctx)
	return md.Get("authorization")
}
