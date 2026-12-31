package ward

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans/rpc"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	machinev1 "github.com/luminyra/ward/api/gen/go/ward/machine/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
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
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: ts.URL + "/", Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(wardsdk.VerifierConfig{Issuer: ts.URL + "/", Apps: []string{"tools"}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Issuer() != ts.URL {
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
	ts.Close()
	other, _ := NewVerifier(wardsdk.VerifierConfig{Issuer: ts.URL, Apps: []string{"tools"}})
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
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	const issuer = "https://ward.invalid"
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(t.Context(), seal.Token{Subject: "u-1", Audience: []string{"tools"}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(wardsdk.VerifierConfig{Issuer: issuer, Apps: []string{"tools"}, JWKSURL: ts.URL + "/internal/keys"})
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

type machines struct {
	machinev1.UnimplementedMachineServiceServer
}

func (machines) GetMachine(_ context.Context, r *machinev1.GetMachineRequest) (*machinev1.Machine, error) {
	switch r.GetMachineId() {
	case "machine_gone":
		return nil, status.Error(codes.NotFound, "no such machine")
	case "machine_down":
		return nil, status.Error(codes.Unavailable, "down")
	}
	owner, _ := strings.CutPrefix(r.GetMachineId(), "machine_of_")
	if owner == r.GetMachineId() {
		owner = ""
	}
	return &machinev1.Machine{Disabled: r.GetMachineId() == "machine_off", OwnerUserId: owner, Roles: []string{"runner"}}, nil
}

type grants struct {
	accessv1.UnimplementedAccessServiceServer
}

func (grants) GetAccess(_ context.Context, r *accessv1.GetAccessRequest) (*accessv1.Access, error) {
	if r.GetUserId() == "vanished" {
		return nil, status.Error(codes.NotFound, "no such user")
	}
	return &accessv1.Access{Roles: []string{"weir.admin"}}, nil
}

func (users) GetUser(ctx context.Context, r *userv1.GetUserRequest) (*userv1.User, error) {
	switch auth := strings.Join(metadataOf(ctx), ""); auth {
	case "Bearer rk_good":
		return nil, status.Error(codes.NotFound, "no such user")
	case "Bearer rk_odd":
		return &userv1.User{Disabled: r.GetUserId() == "off"}, nil
	case "Bearer rk_down":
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
	gs := grpc.NewServer()
	userv1.RegisterUserServiceServer(gs, users{})
	machinev1.RegisterMachineServiceServer(gs, machines{})
	accessv1.RegisterAccessServiceServer(gs, grants{})
	go func() { _ = gs.Serve(listener) }()
	t.Cleanup(gs.Stop)
	// What ward says of a key: odd has that of good, and bad one that it never made.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		is, ok := map[string]string{
			"Bearer rk_good": `{"appId":"good","readOnly":true}`, "Bearer rk_odd": `{"appId":"good","readOnly":true}`, "Bearer rk_full": `{"appId":"full"}`,
		}[r.Header.Get("Authorization")]
		switch {
		case r.URL.Path != "/v1/access/key":
			t.Errorf("asked for %s", r.URL.Path)
		case ok:
			_, _ = io.WriteString(w, is)
		case r.Header.Get("Authorization") == "Bearer rk_down":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(ts.Close)
	d, err := Connect("https://ward.test/", wardsdk.ClientConfig{Address: listener.Addr().String(), Insecure: true,
		SecretKeys: map[string]string{"good": "rk_good", "bad": "rk_bad", "odd": "rk_odd", "down": "rk_down", "full": "rk_full"}}, rpc.ClientOptions{TrustStatus: true},
		&apps.Directory{URL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	if err := d.VerifyApp(ctx, "https://ward.test", "good"); err != nil {
		t.Errorf("good app: %v", err)
	}
	for _, c := range []struct{ issuer, app string }{{"https://other.test", "good"}, {"https://ward.test", "missing"}, {"https://ward.test", "bad"}, {"https://ward.test", "odd"}, {"https://ward.test", "full"}} {
		if err := d.VerifyApp(ctx, c.issuer, c.app); !errors.Is(err, ErrUnknownApp) {
			t.Errorf("%s %s: %v", c.issuer, c.app, err)
		} else if strings.Contains(err.Error(), "rk_") {
			t.Errorf("shows a key: %v", err)
		}
	}
	if err := d.VerifyApp(ctx, "https://ward.test", "down"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("down: %v", err)
	}
	if err := d.ConfirmKey(ctx, "good"); err != nil {
		t.Errorf("the key of good: %v", err)
	}
	if err := d.ConfirmKey(ctx, "odd"); !errors.Is(err, ErrUnknownApp) {
		t.Errorf("the key of another app: %v", err)
	}
	for _, c := range []struct {
		app, user string
		state     access.WardState
		err       error
	}{
		{"odd", "u-1", access.WardActive, nil}, {"odd", "off", access.WardDisabled, nil}, {"good", "u-1", access.WardGone, nil},
		{"good", "machine_on", access.WardActive, nil}, {"good", "machine_off", access.WardDisabled, nil}, {"good", "machine_gone", access.WardGone, nil},
		{"good", "machine_down", access.WardGone, ErrUnavailable}, {"down", "u-1", access.WardGone, ErrUnavailable},
		{"bad", "u-1", access.WardGone, ErrUnknownApp}, {"missing", "u-1", access.WardGone, ErrUnknownApp},
		{"odd", "machine_of_u-1", access.WardActive, nil}, {"odd", "machine_of_off", access.WardDisabled, nil}, {"good", "machine_of_u-1", access.WardGone, nil},
	} {
		if state, err := d.UserState(ctx, c.app, c.user); state != c.state || !errors.Is(err, c.err) || c.err == nil && err != nil {
			t.Errorf("%s of %s: %v, %v", c.user, c.app, state, err)
		}
		if st, err := d.Standing(ctx, c.app, c.user); st.State != c.state || !errors.Is(err, c.err) || c.err == nil && err != nil {
			t.Errorf("standing of %s of %s: %v, %v", c.user, c.app, st, err)
		}
	}
	for _, c := range []struct{ app, user, role, owner string }{{"odd", "u-1", "weir.admin", ""}, {"odd", "machine_of_u-1", "runner", "u-1"}, {"good", "machine_on", "runner", ""}} {
		if st, err := d.Standing(ctx, c.app, c.user); err != nil || !slices.Equal(st.Roles, []string{c.role}) || st.OwnerID != c.owner {
			t.Errorf("standing of %s: %+v, %v", c.user, st, err)
		}
	}
	if st, err := d.Standing(ctx, "odd", "vanished"); err != nil || st.State != access.WardGone {
		t.Errorf("deleted in between: %+v, %v", st, err)
	}
	if access.MachinePrefix != event.MachinePrefix {
		t.Errorf("weir knows machines by %q, ward by %q", access.MachinePrefix, event.MachinePrefix)
	}
}

type sink struct{ got []access.ExternalUser }

func (s *sink) UserChanged(_ context.Context, u access.ExternalUser) error {
	s.got = append(s.got, u)
	return nil
}

func (s *sink) gone(_ context.Context, m event.Message[event.AppData]) error {
	s.got = append(s.got, access.ExternalUser{AppID: m.Data.AppID, Deleted: true})
	return nil
}

func TestWebhook(t *testing.T) {
	secret := hail.NewSecret()
	s := &sink{}
	h, err := Webhook(WebhookConfig{Secrets: []string{secret.Encode()}}, s, s.gone, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{
		`{"type":"user.updated","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{"userId":"u-1","email":"ann@example.com","username":"ann","disabled":true}}}`,
		`{"type":"user.deleted","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{"userId":"u-2","email":"bo@example.com"}}}`,
		`{"type":"user.created","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{}}}`,
		`{"type":"machine.deleted","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","machine":{"machineId":"machine_1","displayName":"Helper"}}}`,
		`{"type":"machine.updated","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","machine":{"machineId":"machine_2","disabled":true}}}`,
		`{"type":"machine.updated","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","machine":{}}}`,
		`{"type":"app.deleted","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools"}}`,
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
		{AppID: "tools", UserID: "machine_1", Name: "Helper", Deleted: true},
		{AppID: "tools", UserID: "machine_2", Disabled: true},
		{AppID: "tools", Deleted: true},
	}
	if !slices.Equal(s.got, want) {
		t.Errorf("got %+v", s.got)
	}
}

// startNATS runs a NATS server with JetStream for the test.
func startNATS(t *testing.T) jetstream.JetStream {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: server.RANDOM_PORT, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return js
}

type channelSink chan access.ExternalUser

func (s channelSink) UserChanged(_ context.Context, u access.ExternalUser) error { s <- u; return nil }

func (s channelSink) gone(_ context.Context, m event.Message[event.AppData]) error {
	s <- access.ExternalUser{AppID: m.Data.AppID, UserID: "everybody", Deleted: true}
	return nil
}

// The consumers start before ward has made its stream, hand over the user and
// machine events of the stream from its beginning, and drop one that does not
// decode instead of holding on to it.
func TestConsumers(t *testing.T) {
	js := startNATS(t)
	got := make(channelSink, 1)
	users, machines, deleted, err := NewConsumers(js, EventsConfig{Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "weir"}, got, got.gone, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*dove.Consumer{users, machines, deleted} {
		if err := c.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond) // a first try without the stream

	pub := dovenats.NewStreamPublisher(js, jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}})
	for i, m := range []struct{ typ, body string }{
		{"user.updated", `{"type":"user.updated","data":"not a user"}`},
		{"user.updated", `{"type":"user.updated","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","user":{"userId":"u-1","email":"ann@example.com","disabled":true}}}`},
		{"machine.deleted", `{"type":"machine.deleted","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools","machine":{"machineId":"machine_1"}}}`},
		{"app.deleted", `{"type":"app.deleted","timestamp":"2026-12-15T00:00:00Z","data":{"appId":"tools"}}`},
	} {
		if err := pub.Publish(t.Context(), dove.Message{ID: "evt_" + strconv.Itoa(i), Topic: "ward.events.tools." + m.typ, Payload: []byte(m.body)}); err != nil {
			t.Fatal(err)
		}
	}
	heard := map[string]access.ExternalUser{}
	for range 3 {
		select {
		case u := <-got:
			heard[u.UserID] = u
		case <-time.After(20 * time.Second):
			t.Fatalf("events missing, got %+v", heard)
		}
	}
	if !heard["u-1"].Disabled || !heard["machine_1"].Deleted || heard["everybody"].AppID != "tools" {
		t.Errorf("got %+v", heard)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, c := range []*dove.Consumer{users, machines, deleted} {
		if err := c.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
	}
	stream, err := js.Stream(ctx, "WARD_EVENTS")
	if err != nil {
		t.Fatal(err)
	}
	for durable := range stream.ListConsumers(ctx).Info() {
		if durable.NumPending != 0 || durable.NumAckPending != 0 {
			t.Errorf("left over: %+v", durable)
		}
	}
}

func metadataOf(ctx context.Context) []string {
	md, _ := metadata.FromIncomingContext(ctx)
	return md.Get("authorization")
}
