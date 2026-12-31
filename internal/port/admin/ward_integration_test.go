//go:build integration

package admin_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/adapter/provider"
	"github.com/luminyra/weir/internal/adapter/quota"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/compose"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/usage"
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
// users is a ward that says the same of every user, or nothing.
type users func() (access.WardState, bool)

func (f users) UserState(context.Context, string, string) (access.WardState, error) {
	state, up := f()
	if !up {
		return state, errors.New("connection refused")
	}
	return state, nil
}

// standing is a ward that says the same of everybody.
type standing access.WardStanding

func (standing) ConfirmKey(context.Context, string) error { return nil }

func (s standing) Standing(context.Context, string, string) (access.WardStanding, error) {
	return access.WardStanding(s), nil
}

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
	state, up := access.WardDisabled, false // what ward answers, and whether
	services := compose.NewServices(compose.Deps{Store: st, Ward: true, SelfServiceApps: []string{"tools"}, WardUsers: users(func() (access.WardState, bool) { return state, up }), Logger: logger}).Bind(gw, nil)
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

	if r := h.must(200, h.call("", "GET", "/weir/v1/auth/methods", "")); !strings.Contains(r.body, `"password":false`) || !strings.Contains(r.body, `"client_id":"tools"`) || !strings.Contains(r.body, issuer) {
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
	h.must(403, h.call("ann.t.k", "POST", "/weir/v1/me/keys", `{"name":"late"}`))
	// Nor does an admin make a key for her, unless they turn her on again,
	// and an update that comes late does not do that.
	if err := id.UserChanged(ctx, access.ExternalUser{AppID: "tools", UserID: "u-ann", Email: "late@example.com"}); err != nil {
		t.Fatal(err)
	}
	if r := h.call("boss.t.k", "POST", "/weir/v1/admin/keys", `{"name":"late","member":"ann"}`); r.status != 400 || !strings.Contains(r.body, "disabled") {
		t.Errorf("a key for a member who is off: %d %s", r.status, r.body)
	}
	h.must(200, h.call("boss.t.k", "PATCH", "/weir/v1/admin/members/ann", `{"disabled":false}`))
	h.must(201, h.call("boss.t.k", "POST", "/weir/v1/admin/keys", `{"name":"kept","member":"ann"}`))
	h.must(403, h.call("ann.t.k", "GET", "/weir/v1/me", ""))
	// She is let in again by a step of its own, which asks ward.
	if r := h.must(200, h.call("boss.t.k", "GET", "/weir/v1/admin/members", "")); strings.Count(r.body, `"ward_deleted":true`) != 1 {
		t.Errorf("members: %s", r.body)
	}
	const readmit = "/weir/v1/admin/members/ann/readmit"
	h.must(400, h.call("boss.t.k", "POST", readmit, `{}`))
	h.must(403, h.call("ann.t.k", "POST", readmit, `{"confirm":true}`))
	if r := h.call("boss.t.k", "POST", readmit, `{"confirm":true}`); r.status != 503 || !strings.Contains(r.body, "nothing was changed") {
		t.Errorf("while ward is away: %d %s", r.status, r.body)
	}
	h.must(403, h.call("ann.t.k", "GET", "/weir/v1/me", ""))
	up = true
	for _, x := range []struct {
		state access.WardState
		says  string
	}{{access.WardDisabled, "ward has disabled this account"}, {access.WardGone, "ward does not have this account"}} {
		state = x.state
		if r := h.call("boss.t.k", "POST", readmit, `{"confirm":true}`); r.status != 400 || !strings.Contains(r.body, x.says) || !strings.Contains(r.body, "nothing was changed") {
			t.Errorf("ward's state %d: %d %s", x.state, r.status, r.body)
		}
		h.must(403, h.call("ann.t.k", "GET", "/weir/v1/me", ""))
	}
	state = access.WardActive
	h.must(200, h.call("boss.t.k", "POST", readmit, `{"confirm":true}`))
	if r := h.must(200, h.call("boss.t.k", "GET", "/weir/v1/admin/members/ann", "")); !strings.Contains(r.body, `"ward_deleted":false`) {
		t.Errorf("ann: %s", r.body)
	}
	h.must(200, h.call("ann.t.k", "GET", "/weir/v1/me", ""))
	h.must(401, h.call(second.v["key"].(string), "GET", "/weir/v1/me", ""))
	audit := h.must(200, h.call("boss.t.k", "GET", "/weir/v1/admin/audit", ""))
	if !strings.Contains(audit.body, "ward user deleted") {
		t.Errorf("audit: %s", audit.body)
	}

	// ann's app may read its own usage, and nothing else.
	toks["bill.t.k"] = access.Identity{Issuer: issuer, AppID: "tools", UserID: "u-bill", Name: "bill", Roles: []string{"weir.usage.read"}}
	toks["lone.t.k"] = access.Identity{Issuer: issuer, AppID: "other", UserID: "u-lone", Name: "lone", Roles: []string{"weir.usage.read"}}
	id.UsageRoles = []string{"weir.usage.read"}
	own := app.Application{ID: uuid.NewV7(), Name: "tools", Allowed: []string{"*"}, WardIssuer: issuer + "/", WardAppID: "tools"}
	foreign := app.Application{ID: uuid.NewV7(), Name: "foreign", Allowed: []string{"*"}}
	for _, a := range []*app.Application{&own, &foreign} {
		if err := st.WriteApplication(ctx, "create", a); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("exact Ward registration lookup", func(t *testing.T) {
		const endpoint = "/weir/v1/admin/apps?"
		query := func(issuer, id string) string {
			return url.Values{"ward_issuer": {issuer}, "ward_app_id": {id}}.Encode()
		}
		exact := endpoint + query(issuer, "tools")
		h.must(403, h.call("bill.t.k", "GET", exact, ""))
		r := h.must(200, h.call("boss.t.k", "GET", exact, ""))
		items := r.v["apps"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["id"] != own.ID.String() || r.v["next"] != nil {
			t.Fatal(r.body)
		}
		for _, q := range []string{query("https://another.test", "tools"), query(issuer, "TOOLS"), query(issuer, "foreign")} {
			r := h.must(200, h.call("boss.t.k", "GET", endpoint+q, ""))
			if items, ok := r.v["apps"].([]any); !ok || len(items) != 0 || r.v["next"] != nil {
				t.Fatal(r.body)
			}
		}
		for _, q := range []string{"ward_issuer=x", "ward_app_id=tools", query(issuer, ""), query("not-a-url", "tools"), query(issuer, " tools "), query(issuer, "tools") + "&limit=1", query(issuer, "tools") + "&after=", query(issuer, "tools") + "&ward_app_id=second"} {
			h.must(400, h.call("boss.t.k", "GET", endpoint+q, ""))
		}
		for name, stored := range map[string]string{"first-link": issuer, "second-link": issuer + "/"} {
			duplicate := app.Application{ID: uuid.NewV7(), Name: name, Allowed: []string{}, WardIssuer: stored, WardAppID: "other"}
			if err := st.WriteApplication(ctx, "create", &duplicate); err != nil {
				t.Fatal(err)
			}
		}
		h.must(409, h.call("boss.t.k", "GET", endpoint+query(issuer, "other"), ""))
	})
	const trace, others = "4bf92f3577b34da6a3ce929d0e0e4736", "00000000000000000000000000000bad"
	if err := st.InsertUsage(ctx, []usage.Record{
		{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &own.ID, TraceID: trace, Status: 499, Route: "chat", Provider: "hush", Credential: "hush", ClientIP: "10.9.8.7", UserAgent: "hush", Cost: 8, CostStatus: usage.CostEstimated},
		{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &foreign.ID, TraceID: trace, Cost: 100},
		{ID: uuid.NewV7(), CreatedAt: time.Now(), ApplicationID: &foreign.ID, TraceID: others, Cost: 100},
	}); err != nil {
		t.Fatal(err)
	}
	costs := h.must(200, h.call("bill.t.k", "GET", "/weir/v1/app/costs/"+trace, ""))
	if costs.v["status"] != "estimated" || costs.v["settled"] != true || costs.v["cost"] != "0.000000008" || len(costs.v["requests"].([]any)) != 1 ||
		strings.Contains(costs.body, "hush") || strings.Contains(costs.body, "10.9.8.7") {
		t.Errorf("costs: %s", costs.body)
	}
	sum := h.must(200, h.call("bill.t.k", "GET", "/weir/v1/app/usage?by=route", ""))
	if sum.v["total_cost"] != "0.000000008" || !strings.Contains(sum.body, `"estimated_cost":"0.000000008"`) {
		t.Errorf("usage: %s", sum.body)
	}
	// weir/sdk reads both answers, and its tests the same files.
	none, err := os.ReadFile("../../../sdk/go/testdata/no_record.json")
	if got := h.must(404, h.call("bill.t.k", "GET", "/weir/v1/app/costs/"+others, "")); err != nil || got.body != string(none) {
		t.Errorf("no record: %s, want %s, %v", got.body, none, err)
	}
	for path, want := range map[string]int{
		"/weir/v1/app/costs/" + others:                         404,
		"/weir/v1/app/costs/nope":                              400,
		"/weir/v1/app/costs/" + trace + "?application=foreign": 400,
		"/weir/v1/app/usage?application=foreign":               400,
		"/weir/v1/app/usage?member=ann":                        400,
		"/weir/v1/app/usage?by=provider":                       400,
		"/weir/v1/me":                                          403,
		"/weir/v1/me/keys":                                     403,
		"/weir/v1/me/usage":                                    403,
		"/weir/v1/admin/apps":                                  403,
		"/weir/v1/admin/usage":                                 403,
		"/weir/v1/admin/usage/recent":                          403,
	} {
		h.must(want, h.call("bill.t.k", "GET", path, ""))
	}
	h.must(403, h.call("bill.t.k", "POST", "/weir/v1/me/keys", `{"name":"x"}`))
	h.must(403, h.call("bill.t.k", "PATCH", "/weir/v1/admin/apps/tools", `{"durable_usage":true}`))
	h.must(403, h.call("lone.t.k", "GET", "/weir/v1/app/usage", "")) // the link is ambiguous
	h.must(403, h.call("guest.t.k", "GET", "/weir/v1/app/costs/"+trace, ""))
	if r := h.must(200, h.call("boss.t.k", "GET", "/weir/v1/admin/members", "")); strings.Contains(r.body, "u-bill") {
		t.Errorf("a member was made: %s", r.body)
	}
	// An admin names the application.
	h.must(400, h.call("boss.t.k", "GET", "/weir/v1/app/costs/"+trace, ""))
	h.must(404, h.call("boss.t.k", "GET", "/weir/v1/app/costs/"+trace+"?application=nope", ""))
	if r := h.must(200, h.call("boss.t.k", "GET", "/weir/v1/app/costs/"+trace+"?application=foreign", "")); r.v["cost"] != "0.0000001" {
		t.Errorf("costs for an admin: %s", r.body)
	}
	if r := h.must(200, h.call("boss.t.k", "PATCH", "/weir/v1/admin/apps/tools", `{"durable_usage":true}`)); r.v["durable_usage"] != true {
		t.Errorf("application: %s", r.body)
	}

	// Members ward does not let in.
	id.MemberRoles = []string{"weir.user"}
	h.must(403, h.call("guest.t.k", "GET", "/weir/v1/me", ""))
	id.MemberRoles = nil
	h.must(200, h.call("guest.t.k", "GET", "/weir/v1/me", ""))

	// An app that several services share lets their other operators in
	// nowhere, and the members it made before no longer; admins come in, and
	// the other apps are as before.
	toks["olga.t.k"] = access.Identity{Issuer: issuer, AppID: "ops", UserID: "u-olga", Name: "olga", Roles: []string{"weir.admin"}}
	toks["pete.t.k"] = access.Identity{Issuer: issuer, AppID: "ops", UserID: "u-pete", Name: "pete", Roles: []string{"till.admin"}}
	h.must(200, h.call("pete.t.k", "GET", "/weir/v1/me", ""))
	adminKey := h.must(201, h.call("olga.t.k", "POST", "/weir/v1/admin/keys", `{"name":"olga","member":"olga","admin":true}`)).v["key"].(string)
	h.must(200, h.call(adminKey, "GET", "/weir/v1/admin/members", ""))
	id.AdminOnlyApps = []string{"ops"}
	toks["quin.t.k"] = access.Identity{Issuer: issuer, AppID: "ops", UserID: "u-quin", Name: "quin", Roles: []string{"till.admin"}}
	toks["rhea.t.k"] = access.Identity{Issuer: issuer, AppID: "ops", UserID: "u-rhea", Name: "rhea", Roles: []string{"weir.usage.read"}}
	for _, token := range []string{"pete.t.k", "quin.t.k", "rhea.t.k"} {
		for _, path := range []string{"/weir/v1/me", "/weir/v1/me/keys", "/weir/v1/app/usage", "/weir/v1/app/costs/" + trace, "/weir/v1/admin/members"} {
			if r := h.must(403, h.call(token, "GET", path, "")); !strings.Contains(r.body, "not allowed to use weir") {
				t.Errorf("%s %s: %s", token, path, r.body)
			}
		}
		h.must(403, h.call(token, "POST", "/weir/v1/me/keys", `{"name":"x"}`))
	}
	h.must(200, h.call("guest.t.k", "GET", "/weir/v1/me", ""))
	if r := h.must(200, h.call("olga.t.k", "GET", "/weir/v1/admin/members", "")); strings.Contains(r.body, "u-quin") || strings.Contains(r.body, "u-rhea") {
		t.Errorf("a member was made: %s", r.body)
	}
	// Models take keys alone, never a ward token, an admin's either.
	for _, token := range []string{"olga.t.k", "pete.t.k"} {
		h.must(401, h.call(token, "GET", "/v1/models", ""))
		h.must(401, h.call(token, "POST", "/v1/chat/completions", `{"model":"m","messages":[]}`))
	}
	// ops is no app whose members make keys for themselves; an admin does.
	id.AdminOnlyApps = nil
	if r := h.must(403, h.call("pete.t.k", "POST", "/weir/v1/me/keys", `{"name":"x"}`)); !strings.Contains(r.body, "only an administrator") {
		t.Errorf("a member's own key: %s", r.body)
	}
	if r := h.must(200, h.call("pete.t.k", "GET", "/weir/v1/me/key-options", "")); !strings.Contains(r.body, `"models":[]`) {
		t.Errorf("a member's key options: %s", r.body)
	}
	h.must(201, h.call("olga.t.k", "POST", "/weir/v1/me/keys", `{"name":"own"}`))
	id.AdminOnlyApps = []string{"ops"}
	// The check asks ward about olga without her token: her admin key is none
	// from then on.
	says := standing{State: access.WardActive, Roles: []string{"weir.admin"}}
	if err := id.Check(ctx, says, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	h.must(200, h.call(adminKey, "GET", "/weir/v1/admin/members", ""))
	says.Roles = nil
	if err := id.Check(ctx, says, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	h.must(403, h.call(adminKey, "GET", "/weir/v1/admin/members", ""))
	h.must(200, h.call("olga.t.k", "GET", "/weir/v1/me", ""))
	h.must(200, h.call(adminKey, "GET", "/weir/v1/admin/members", ""))
	// Once ward says that olga is no admin, her admin key is none either.
	toks["olga.t.k"] = access.Identity{Issuer: issuer, AppID: "ops", UserID: "u-olga", Name: "olga"}
	h.must(403, h.call("olga.t.k", "GET", "/weir/v1/me", ""))
	h.must(403, h.call(adminKey, "GET", "/weir/v1/admin/members", ""))
}
