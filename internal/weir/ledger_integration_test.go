//go:build integration

package weir

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/port/gateway"
)

// A usage table that takes no writes must slow down the application that
// waits for its usage alone, not the others.
func TestLedgerSlowsOnlyItsApplication(t *testing.T) {
	prices := filepath.Join(t.TempDir(), "prices.json")
	if err := os.WriteFile(prices, []byte(`[{"model":"up-model","price":{"rates":{"input_tokens":"3","output_tokens":"15"}}}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	dsn, secret := dbtest.URL(t), safe.GenerateKey()
	// Use only the fixture prices. A scheduled catalog sync would contact
	// external services during the lock test and compete for shutdown time.
	env := map[string]string{"WEIR_DATABASE_URL": dsn, "WEIR_SECRETS_KEY": secret, "WEIR_LISTEN": "127.0.0.1:0", "WEIR_INTERNAL_DISABLED": "true",
		"WEIR_PRICING_CATALOG_FILE": prices, "WEIR_CATALOG_DISABLED": "true", "WEIR_LIFECYCLE_SHUTDOWN_TIMEOUT": "10s"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	log, started, done := &syncBuffer{}, make(chan string, 1), make(chan error, 1)
	go func() {
		done <- Run(ctx, nil, Options{Version: "test", Log: log, Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
			Started: func(a map[string]net.Addr) { started <- "http://" + a["public"].String() }})
	}()
	var base string
	select {
	case base = <-started:
	case err := <-done:
		t.Fatalf("weir stopped: %v\n%s", err, log.String())
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","created":1,"model":"up-model","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer up.Close()

	db, err := cask.Open("pgx", cask.PoolConfig{URL: dsn}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := persistence.New(db, dbtest.Keyring(t))
	root := access.Member{Name: "root", Role: access.RoleAdmin}
	if err := st.CreateMember(t.Context(), &root); err != nil {
		t.Fatal(err)
	}
	admin, rec, _ := seal.GenerateAPIKey(gateway.KeyPrefix)
	if err := st.CreateKey(t.Context(), &access.Key{ID: rec.ID, Hash: rec.Hash, MemberID: root.ID, Admin: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the admin", func() bool { code, _ := call(t, admin, "GET", base+"/weir/v1/me", ""); return code == 200 })
	manage := func(path, body string) string {
		t.Helper()
		code, out := call(t, admin, "POST", base+"/weir/v1/admin/"+path, body)
		if code >= 300 {
			t.Fatalf("%s: %d %s", path, code, out)
		}
		return out
	}
	manage("providers", fmt.Sprintf(`{"name":"up","preset":"openai-compatible","credential":"x","endpoints":{"openai":%q}}`, up.URL+"/v1"))
	manage("routes", `{"name":"chat","targets":[{"provider":"up","model":"up-model"}]}`)
	keyOf := func(app string, durable bool) string {
		manage("apps", fmt.Sprintf(`{"name":%q,"allowed":["*"],"durable_usage":%v}`, app, durable))
		var k struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal([]byte(manage("keys", fmt.Sprintf(`{"member":"root","application":%q,"name":%q}`, app, app))), &k); err != nil {
			t.Fatal(err)
		}
		return k.Key
	}
	charging, plain := keyOf("charging", true), keyOf("plain", false)
	const ask = `{"model":"chat","messages":[{"role":"user","content":"hi"}]}`
	for _, k := range []string{charging, plain} {
		eventually(t, "the route", func() bool { code, _ := call(t, k, "POST", base+"/v1/chat/completions", ask); return code == 200 })
	}

	const held = 6 * time.Second
	for _, table := range []string{"usage_logs", "usage_pending"} {
		t.Run(table, func(t *testing.T) {
			locked, free := make(chan struct{}), make(chan error, 1)
			go func() {
				free <- db.Tx(t.Context(), func(ctx context.Context) error {
					_, err := db.Exec(ctx, "LOCK TABLE "+table+" IN SHARE ROW EXCLUSIVE MODE")
					close(locked)
					time.Sleep(held)
					return err
				})
			}()
			<-locked
			ctx, cancel := context.WithTimeout(t.Context(), held-time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var refused, slowest atomic.Int64
			for range 64 {
				wg.Go(func() {
					for ctx.Err() == nil {
						began := time.Now()
						if code, _ := call(t, charging, "POST", base+"/v1/chat/completions", ask); code == 503 {
							refused.Add(1)
						}
						slowest.Store(max(slowest.Load(), int64(time.Since(began))))
					}
				})
			}
			time.Sleep(500 * time.Millisecond)
			var took []time.Duration
			for ctx.Err() == nil {
				began := time.Now()
				if code, body := call(t, plain, "POST", base+"/v1/chat/completions", ask); code != 200 {
					t.Errorf("the other application got %d %s", code, body)
				}
				took = append(took, time.Since(began))
				time.Sleep(50 * time.Millisecond)
			}
			wg.Wait()
			if err := <-free; err != nil {
				t.Fatal(err)
			}
			slices.Sort(took)
			t.Logf("the other application: %d requests, median %s, longest %s; charging: %d refused, longest %s",
				len(took), took[len(took)/2], took[len(took)-1], refused.Load(), time.Duration(slowest.Load()))
			if took[len(took)-1] > time.Second || refused.Load() == 0 {
				t.Errorf("the other application waited %s; %d refused", took[len(took)-1], refused.Load())
			}
		})
	}
	eventually(t, "the usage to be stored again", func() bool {
		code, _ := call(t, charging, "POST", base+"/v1/chat/completions", ask)
		return code == 200
	})
	// As in TestServe, release unused connections before stopping the listener.
	http.DefaultClient.CloseIdleConnections()
	cancel()
	if err := <-done; err != nil || strings.Contains(log.String(), "panic") {
		t.Errorf("weir stopped: %v", err)
	}
}
