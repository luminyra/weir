package weir_test

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
)

func member(t *testing.T, tr roundTrip) *weir.MemberClient {
	t.Helper()
	m, err := weir.NewMember(config("user-token", tr))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMember(t *testing.T) {
	var n atomic.Int32
	m := member(t, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Error("wrong user credential")
		}
		status := http.StatusOK
		var body, want string
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /weir/v1/me":
			body = `{"member":{"id":"m","name":"Alice","ward_user_id":"u"},"ward":{"user_id":"u","organization_roles":["reader"]}}`
		case "PATCH /weir/v1/me":
			want = `{"avatar":""}`
			body = `{"id":"m","name":"Alice"}`
		case "GET /weir/v1/me/keys?after=one%2Btwo&limit=1":
			body = `{"keys":[{"id":"k","rpm":10,"allowed":["a"]}],"next":"more"}`
		case "GET /weir/v1/me/key-options":
			body = `{"models":["a"],"default_rpm":20,"default_tpm":4000}`
		case "POST /weir/v1/me/keys":
			want = `{"name":"new","allowed":["a"],"rpm":10,"expires_at":"2026-12-31T00:00:00Z"}`
			body = `{"key":"single-use","record":{"id":"k","name":"new"}}`
			status = http.StatusCreated
		case "DELETE /weir/v1/me/keys/k":
			body = `{"id":"k","revoked_at":"2026-12-13T00:00:00Z"}`
		case "GET /weir/v1/me/budgets":
			body = `{"budgets":[{"subject":"member:m","limits":[{"window":"day","max":"1","spent":"0.1","reserved":"0"},{"window":"month","max":"20"}]}]}`
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		if want != "" {
			var a, b map[string]any
			data, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("Content-Type") != "application/json" || json.Unmarshal(data, &a) != nil || json.Unmarshal([]byte(want), &b) != nil || !reflect.DeepEqual(a, b) {
				t.Errorf("body %s, want %s", data, want)
			}
		}
		return says(&n, status, body)(r)
	})
	ctx := t.Context()
	if me, err := m.Me(ctx); err != nil || me.Ward == nil || me.Ward.UserID != me.Member.WardUserID || me.Member.Name != "Alice" {
		t.Fatal(me, err)
	}
	clear := ""
	if profile, err := m.UpdateMe(ctx, weir.ProfilePatch{Avatar: &clear}); err != nil || profile.ID != "m" {
		t.Fatal(profile, err)
	}
	if page, err := m.ListKeys(ctx, 1, "one+two"); err != nil || page.Next != "more" || len(page.Keys) != 1 || page.Keys[0].RPM != 10 {
		t.Fatal(page, err)
	}
	if options, err := m.KeyOptions(ctx); err != nil || len(options.Models) != 1 || options.DefaultRPM != 20 || options.DefaultTPM != 4000 {
		t.Fatal(options, err)
	}
	expiry := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	key, err := m.CreateKey(ctx, weir.CreateKeyRequest{Name: "new", Allowed: []string{"a"}, RPM: 10, ExpiresAt: &expiry})
	if err != nil || key.Key != "single-use" || key.Record.ID != "k" {
		t.Fatal("key issuance", err)
	}
	if revoked, err := m.RevokeKey(ctx, key.Record.ID); err != nil || revoked.RevokedAt == nil {
		t.Fatal(revoked, err)
	}
	list, err := m.Budgets(ctx)
	if err != nil || len(list) != 1 || len(list[0].Limits) != 2 {
		t.Fatal(list, err)
	}
	day, month := list[0].Limits[0], list[0].Limits[1]
	if day.Spent == nil || *day.Spent != 10*toll.Cent || day.Reserved == nil || *day.Reserved != 0 || month.Spent != nil || n.Load() != 7 {
		t.Error(day, month, n.Load())
	}
}

func TestMemberErrors(t *testing.T) {
	ctx := t.Context()
	if _, err := weir.NewMember(weir.ClientConfig{}); err == nil {
		t.Error("missing config")
	}
	var n atomic.Int32
	m := member(t, says(&n, 503, "{}"))
	for _, id := range []string{"", ".", "..", "a/b", "a\\b"} {
		if _, err := m.RevokeKey(ctx, id); !errors.Is(err, weir.ErrArgument) {
			t.Error(id, err)
		}
	}
	if _, err := m.ListKeys(ctx, -1, ""); !errors.Is(err, weir.ErrArgument) || n.Load() != 0 {
		t.Error(err, n.Load())
	}
	if _, err := m.CreateKey(ctx, weir.CreateKeyRequest{}); !errors.Is(err, weir.ErrUnavailable) || n.Load() != 1 {
		t.Error("issuance must not retry", err, n.Load())
	}
	if _, err := m.UpdateMe(ctx, weir.ProfilePatch{}); !errors.Is(err, weir.ErrUnavailable) || n.Load() != 2 {
		t.Error("patch must not retry", err, n.Load())
	}
	if _, err := m.RevokeKey(ctx, "k"); !errors.Is(err, weir.ErrUnavailable) || n.Load() != 3 {
		t.Error("revocation must not retry", err, n.Load())
	}
	for _, body := range []string{`{"key":"secret"}`, `{"key":"secret","record":{"id":[]}}`} {
		key, err := member(t, says(&n, 201, body)).CreateKey(ctx, weir.CreateKeyRequest{})
		if !errors.Is(err, weir.ErrUnexpected) || key.Key != "" || strings.Contains(err.Error(), "secret") {
			t.Error("unusable key response")
		}
	}
	m = member(t, says(&n, 403, "{}"))
	_, err := m.ListKeys(ctx, 0, "")
	_, optionsErr := m.KeyOptions(ctx)
	_, budgetErr := m.Budgets(ctx)
	_, meErr := m.Me(ctx)
	for _, e := range []error{err, optionsErr, budgetErr, meErr} {
		if !errors.Is(e, weir.ErrForbidden) {
			t.Error(e)
		}
	}
}

func TestKeyIdentity(t *testing.T) {
	var n atomic.Int32
	m := member(t, says(&n, 200, `{"member":{"id":"m"},"key":{"id":"k"},"application":{"id":"app","name":"tools"}}`))
	if me, err := m.Me(t.Context()); err != nil || me.Ward != nil || me.Key == nil || me.Key.ID != "k" || me.Application == nil || me.Application.ID != "app" {
		t.Fatal(me, err)
	}
}

func TestIncompleteMemberReply(t *testing.T) {
	var n atomic.Int32
	m := member(t, says(&n, 200, "{}"))
	ctx := t.Context()
	_, keysErr := m.ListKeys(ctx, 0, "")
	_, optionsErr := m.KeyOptions(ctx)
	_, budgetErr := m.Budgets(ctx)
	_, meErr := m.Me(ctx)
	_, patchErr := m.UpdateMe(ctx, weir.ProfilePatch{})
	_, revokeErr := m.RevokeKey(ctx, "k")
	for _, err := range []error{keysErr, optionsErr, budgetErr, meErr, patchErr, revokeErr} {
		if !errors.Is(err, weir.ErrUnexpected) {
			t.Error(err)
		}
	}
}
