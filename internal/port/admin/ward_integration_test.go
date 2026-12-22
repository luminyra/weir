//go:build integration

package admin_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/gateway"
)

// tokens stands in for ward's verifier: each token names an identity.
type tokens map[string]access.Identity

func (t tokens) Verify(_ context.Context, token string) (access.Identity, error) {
	if id, ok := t[token]; ok {
		return id, nil
	}
	return access.Identity{}, seal.ErrUnauthenticated
}

// TestWardMembers signs members in with ward tokens: the first call makes
// the member, ward's roles make admins, members make and revoke their own
// keys, and a user ward deletes loses access and keys.
func TestWardMembers(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	logger := slog.New(slog.DiscardHandler)
	wire := provider.NewWire()
	router, err := inference.NewRouter(inference.Build(inference.Data{}, wire, clients), inference.RouterOptions{Quota: quota.Reader{}, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	gw, err := gateway.New(router, gateway.Options{Keys: st, Wire: wire, Logger: logger, KeyCacheTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	services := compose.NewServices(compose.Deps{Store: st, Ward: true, Logger: logger}).Bind(gw, nil)
	issuer := "https://ward.test"
	toks := tokens{
		"boss.t.k":  {Issuer: issuer, AppID: "tools", UserID: "u-boss", Email: "boss@example.com", Name: "boss", Roles: []string{"weir.admin"}},
		"ann.t.k":   {Issuer: issuer, AppID: "tools", UserID: "u-ann", Email: "ann@example.com", Name: "ann", OrganizationID: "org-acme"},
		"guest.t.k": {Issuer: issuer, AppID: "tools", UserID: "u-guest", Name: "guest", Roles: []string{"viewer"}},
	}
	id := &identity.Service{Repository: st, Tokens: toks, AdminRoles: []string{"weir.admin"}, Logger: logger}
	id.KeysRevoked = func(_ context.Context, ids []string) {
		for _, k := range ids {
			gw.ForgetKey(k)
		}
	}
	mux := http.NewServeMux()
	mux.Handle(admin.Prefix, admin.New(admin.Options{Services: services.Admin(), Auth: gw, Tokens: id, Ward: &admin.WardSignIn{Issuer: issuer, ClientID: "tools"}}))
	mux.Handle("/", gw)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h := &harness{t: t, st: st, gw: gw, srv: srv}

	if r := h.must(200, h.call("", "GET", "/weir/v1/auth/methods", "")); !strings.Contains(r.body, `"client_id":"tools"`) || !strings.Contains(r.body, issuer) {
		t.Fatalf("sign-in methods: %s", r.body)
	}
	me := h.must(200, h.call("ann.t.k", "GET", "/weir/v1/me", ""))
	if !strings.Contains(me.body, `"ward_user_id":"u-ann"`) || !strings.Contains(me.body, `"organization_id":"org-acme"`) {
		t.Fatalf("me: %s", me.body)
	}
	h.must(403, h.call("ann.t.k", "GET", "/weir/v1/admin/members", ""))
	h.must(401, h.call("bad.t.k", "GET", "/weir/v1/me", ""))
	h.must(200, h.call("boss.t.k", "GET", "/weir/v1/admin/members", ""))
	if r := h.call("boss.t.k", "POST", "/weir/v1/admin/members", `{"name":"local","role":"member"}`); r.status != 400 || !strings.Contains(r.body, "ward signs") {
		t.Fatalf("manual member: %d %s", r.status, r.body)
	}

	// Ward says its users' roles; the rest of a member stays weir's.
	if r := h.call("boss.t.k", "PATCH", "/weir/v1/admin/members/ann", `{"role":"admin"}`); r.status != 400 || !strings.Contains(r.body, "role") {
		t.Fatalf("role of a ward user: %d %s", r.status, r.body)
	}
	h.must(200, h.call("boss.t.k", "PATCH", "/weir/v1/admin/members/ann", `{"max_concurrency":3}`))
	if r := h.must(200, h.call("ann.t.k", "GET", "/weir/v1/me/key-options", "")); !strings.Contains(r.body, `"models":[]`) || !strings.Contains(r.body, `"default_rpm":0`) {
		t.Fatalf("key options: %s", r.body)
	}

	// The project of ann's organization takes her keys.
	h.must(201, h.call("boss.t.k", "POST", "/weir/v1/admin/projects", `{"name":"acme","ward_organization_id":"org-acme"}`))
	created := h.must(201, h.call("ann.t.k", "POST", "/weir/v1/me/keys", `{"name":"laptop"}`))
	record := created.v["record"].(map[string]any)
	if record["project_id"] == nil || record["admin"] != false {
		t.Fatalf("own key: %s", created.body)
	}
	key, keyID := created.v["key"].(string), record["id"].(string)
	h.must(200, h.call(key, "GET", "/weir/v1/me", ""))
	if list := h.must(200, h.call("ann.t.k", "GET", "/weir/v1/me/keys", "")); !strings.Contains(list.body, keyID) {
		t.Fatalf("own keys: %s", list.body)
	}
	h.must(403, h.call(key, "POST", "/weir/v1/me/keys", `{}`))
	h.must(404, h.call("boss.t.k", "DELETE", "/weir/v1/me/keys/"+keyID, ""))
	if r := h.must(200, h.call("ann.t.k", "DELETE", "/weir/v1/me/keys/"+keyID, "")); r.v["revoked_at"] == nil {
		t.Fatalf("revoke: %s", r.body)
	}
	h.must(401, h.call(key, "GET", "/weir/v1/me", ""))

	// ward deletes ann: her member is disabled and her keys revoked.
	second := h.must(201, h.call("ann.t.k", "POST", "/weir/v1/me/keys", `{"name":"ci"}`))
	if err := id.UserChanged(ctx, access.ExternalUser{AppID: "tools", UserID: "u-ann", Deleted: true}); err != nil {
		t.Fatal(err)
	}
	h.must(401, h.call(second.v["key"].(string), "GET", "/weir/v1/me", ""))
	h.must(403, h.call("ann.t.k", "GET", "/weir/v1/me", ""))
	audit := h.must(200, h.call("boss.t.k", "GET", "/weir/v1/admin/audit", ""))
	if !strings.Contains(audit.body, "ward user deleted") {
		t.Errorf("audit: %s", audit.body)
	}

	// Members ward does not let in.
	id.MemberRoles = []string{"weir.user"}
	h.must(403, h.call("guest.t.k", "GET", "/weir/v1/me", ""))
}
