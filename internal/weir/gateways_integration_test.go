//go:build integration

package weir

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/port/gateway"
)

func TestGatewayPlanes(t *testing.T) {
	dsn := dbtest.URL(t)
	key := safe.GenerateKey()
	env := map[string]string{"WEIR_DATABASE_URL": dsn, "WEIR_SECRETS_KEY": key, "WEIR_LISTEN": "127.0.0.1:0", "WEIR_INTERNAL_ADDRESS": "127.0.0.1:0", "WEIR_RELOAD_INTERVAL": "1h", "WEIR_PROBE_DISABLED": "true", "WEIR_QUOTA_DISABLED": "true", "WEIR_CATALOG_DISABLED": "true"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	start := func(mode string) (string, string) {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		started := make(chan map[string]net.Addr, 1)
		done := make(chan error, 1)
		log := &syncBuffer{}
		go func() {
			done <- Run(ctx, nil, Options{Mode: mode, Version: "test", Log: log, Lookup: lookup, Started: func(a map[string]net.Addr) { started <- a }})
		}()
		select {
		case a := <-started:
			t.Cleanup(func() {
				cancel()
				if err := <-done; err != nil || t.Failed() {
					t.Logf("%s %v\n%s", mode, err, log.String())
					if err != nil {
						t.Fail()
					}
				}
			})
			return "http://" + a["public"].String(), "http://" + a["internal"].String()
		case err := <-done:
			t.Fatalf("%s stopped: %v\n%s", mode, err, log.String())
		case <-time.After(30 * time.Second):
			t.Fatalf("%s timed out\n%s", mode, log.String())
		}
		return "", ""
	}
	public, _ := start("control")
	// Bootstrap an admin straight in the database, as weir admin bootstrap
	// does.
	db, err := cask.Open("pgx", cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, _ := safe.ParseKey(key)
	ring, _ := safe.NewKeyring(safe.Key{ID: "1", Secret: raw})
	ring = ring.WithScheme(config.Scheme)
	st := persistence.New(db, ring)
	root := access.Member{Name: "root", Role: access.RoleAdmin}
	if err := st.CreateMember(t.Context(), &root); err != nil {
		t.Fatal(err)
	}
	adminKey, rec, _ := seal.GenerateAPIKey(gateway.KeyPrefix)
	if err := st.CreateKey(t.Context(), &access.Key{ID: rec.ID, Hash: rec.Hash, MemberID: root.ID, Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the admin to be known", func() bool {
		status, _ := call(t, adminKey, "GET", public+"/weir/v1/me", "")
		return status == 200
	})
	const admin = "/weir/v1/admin/"
	const path = admin + "gateways"
	request := func(want int, method, url, body string) string {
		t.Helper()
		status, reply := call(t, adminKey, method, url, body)
		if status != want {
			t.Fatalf("%s %s got %d %s want %d", method, url, status, reply, want)
		}
		return reply
	}
	get := func() gateways.Status {
		t.Helper()
		reply := request(200, "GET", public+path, "")
		var state gateways.Status
		if err := json.Unmarshal([]byte(reply), &state, json.RejectUnknownMembers(true)); err != nil {
			t.Fatal(err)
		}
		if state.Mode != "control" || state.Draft == "" || state.Nodes == nil || state.Releases == nil || state.Changes.Routes == nil || state.Changes.Providers == nil || strings.Contains(reply, "sk-") {
			t.Fatal(reply)
		}
		return state
	}
	gw, internal := start("gateway")
	request(404, "GET", public+"/v1/models", "")
	request(404, "GET", gw+path, "")
	request(503, "GET", gw+"/v1/models", "")
	if status, _ := call(t, "", "GET", public+path, ""); status != 401 {
		t.Fatal(status)
	}
	first := get()
	if first.Revision != 0 {
		t.Fatal(first)
	}
	type hit struct{ model, auth string }
	hits := make(chan hit, 10)
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model string `json:"model"`
		}
		if err := json.UnmarshalRead(r.Body, &input); err != nil {
			t.Error(err)
		}
		hits <- hit{input.Model, r.Header.Get("Authorization")}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`)
	}))
	defer good.Close()
	request(201, "POST", public+admin+"providers", fmt.Sprintf(`{"name":"good","preset":"openai-compatible","endpoints":{"openai":%q},"credential":"sk-1"}`, good.URL+"/v1"))
	request(201, "POST", public+admin+"routes", `{"name":"chat","targets":[{"provider":"good","model":"up-model"}]}`)
	publish := func(want int, state gateways.Status) {
		request(want, "POST", public+path+"/publish", fmt.Sprintf(`{"revision":%d,"draft":%q}`, state.Revision, state.Draft))
	}
	wait := func(rev int64, drain bool) gateways.Node {
		var node gateways.Node
		eventually(t, "node acknowledgement", func() bool {
			state := get()
			if len(state.Nodes) != 1 {
				return false
			}
			node = state.Nodes[0]
			return node.Online && node.Revision == rev && node.AppliedDrain == drain && node.Draining == drain
		})
		return node
	}
	infer := func(model, credential string) {
		request(200, "POST", gw+"/v1/chat/completions", `{"model":"chat","max_tokens":1,"messages":[{"role":"user","content":"ping"}]}`)
		select {
		case got := <-hits:
			if got != (hit{model, "Bearer " + credential}) {
				t.Fatalf("wrong upstream: %v", got)
			}
		default:
			t.Fatal("no upstream request")
		}
	}
	publish(409, first)
	draft := get()
	if len(draft.Changes.Providers) != 1 || len(draft.Changes.Routes) != 1 {
		t.Fatal(draft)
	}
	publish(200, draft)
	publish(409, draft)
	wait(1, false)
	infer("up-model", "sk-1")
	request(200, "PATCH", public+admin+"routes/chat", `{"targets":[{"provider":"good","model":"other"}]}`)
	infer("up-model", "sk-1")
	second := get()
	publish(200, second)
	wait(2, false)
	infer("other", "sk-1")
	request(200, "PATCH", public+admin+"providers/good", `{"credential":"sk-2"}`)
	request(200, "POST", public+path+"/rollback", `{"revision":2,"source":1}`)
	n := wait(3, false)
	if s := get(); s.Draft != second.Draft || len(s.Releases) != 3 || s.Releases[0].Source != 1 {
		t.Fatal(s)
	}
	infer("up-model", "sk-2")
	drain := func(desired bool) {
		request(200, "POST", public+path+"/drain", fmt.Sprintf(`{"id":%q,"draining":%t}`, n.ID, desired))
		wait(3, desired)
	}
	drain(true)
	request(503, "GET", internal+"/readyz", "")
	request(503, "GET", gw+"/v1/models", "")
	drain(false)
	request(200, "GET", internal+"/readyz", "")
	infer("up-model", "sk-2")
	request(200, "PATCH", public+admin+"providers/good", fmt.Sprintf(`{"endpoints":{"openai":%q}}`, good.URL+"/other"))
	request(409, "POST", public+path+"/rollback", `{"revision":3,"source":2}`)
	eventually(t, "incompatible endpoint fenced", func() bool { return get().Nodes[0].Error })
	if status, _ := call(t, adminKey, "POST", gw+"/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"ping"}]}`); status == 200 || len(hits) != 0 {
		t.Fatal("sent request to unpublished endpoint")
	}
	audit := request(200, "GET", public+admin+"audit?limit=100", "")
	for _, action := range []string{"publish", "rollback", "drain", "resume"} {
		if !strings.Contains(audit, `"action":"`+action+`"`) {
			t.Error(action, audit)
		}
	}
}

// Each process uses a distinct owner. A delayed shutdown of the old
// process must not release a newer lease with the same stable node name.
func TestGatewayLease(t *testing.T) {
	ctx := t.Context()
	dsn := dbtest.URL(t)
	db, err := cask.Open("pgx", cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, _ := safe.ParseKey(safe.GenerateKey())
	ring, _ := safe.NewKeyring(safe.Key{ID: "1", Secret: raw})
	store := persistence.New(db, ring.WithScheme(config.Scheme))
	if err := persistence.MigrateAll(ctx, db, store); err != nil {
		t.Fatal(err)
	}
	node := gateways.Node{ID: "edge-1", Version: "test"}
	a, b := uuid.NewV7().String(), uuid.NewV7().String()
	beat := func(owner string, want bool, conflict bool) {
		t.Helper()
		got, err := store.Heartbeat(ctx, owner, node)
		if conflict {
			if !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("expected owner conflict, got %v", err)
			}
		} else if err != nil || got != want {
			t.Fatalf("drain=%t err=%v", got, err)
		}
	}
	beat(a, false, false)
	beat(b, false, true)
	if err := store.DrainGateway(ctx, node.ID, true); err != nil {
		t.Fatal(err)
	}
	beat(a, true, false)
	if err := store.LeaveGateway(ctx, node.ID, a); err != nil {
		t.Fatal(err)
	}
	if err := store.DrainGateway(ctx, node.ID, false); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE gateway_nodes SET seen_at=now()-interval '8 days'"); err != nil {
		t.Fatal(err)
	}
	if err := store.SweepGateways(ctx); err != nil {
		t.Fatal(err)
	}
	beat(b, true, false)
	if err := store.LeaveGateway(ctx, node.ID, a); err != nil {
		t.Fatal(err)
	}
	beat(a, false, true)
	if _, err := db.Exec(ctx, "UPDATE gateway_nodes SET seen_at=now()-interval '20 seconds'"); err != nil {
		t.Fatal(err)
	}
	beat(a, true, false)
	beat(b, false, true)
}
