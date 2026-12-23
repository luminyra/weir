//go:build integration

package persistence_test

import (
	"context"
	"encoding/json/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// A burst of requests for a lapsing shared grant refreshes it once.
func TestSharedTokenRefreshesOnce(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	grant := upstream.OAuthGrant{Preset: upstream.PresetGrok, Owner: uuid.NewV7(), ClientID: "c", Subject: "s",
		Access: "old", Refresh: "r1", Expires: time.Now().Add(-time.Minute)}
	secret, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	p := upstream.Provider{Name: "grok", Preset: upstream.PresetGrok, Credentials: []upstream.Credential{{Label: "a", Secret: string(secret)}}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	creds, err := st.Credentials(ctx, p.ID)
	if err != nil || len(creds) != 1 {
		t.Fatalf("credentials %v %v", creds, err)
	}
	var calls, inUse atomic.Int32
	refresh := func(_ context.Context, g upstream.OAuthGrant) (upstream.OAuthGrant, error) {
		calls.Add(1)
		time.Sleep(100 * time.Millisecond) // the upstream round trip
		// Only the refresh's own transaction holds a connection: the
		// requests waiting for it do not. On a busy machine, some of them
		// may still be reading the grant before they wait.
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			n := int32(db.Pool().Stats().InUse)
			inUse.Store(n)
			if n == 1 || time.Now().After(deadline) {
				break
			}
		}
		g.Access, g.Refresh, g.Expires = "new", "r2", time.Now().Add(time.Hour)
		return g, nil
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			g, err := st.SharedToken(ctx, creds[0].ID, upstream.PresetGrok, time.Minute, refresh)
			if err != nil || g.Access != "new" {
				t.Errorf("token %q %v", g.Access, err)
			}
		})
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Errorf("refreshed %d times, want once", n)
	}
	if n := inUse.Load(); n != 1 {
		t.Errorf("%d connections in use during the refresh, want 1", n)
	}
}
