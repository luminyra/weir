//go:build integration

package alerts_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/hail"

	"github.com/luminyra/weir/internal/adapter/alerts"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/domain/alert"
)

func TestEmitAndDeliver(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	var mu sync.Mutex
	got := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.URL.Path] = append(got[r.URL.Path], string(b))
		mu.Unlock()
	}))
	defer srv.Close()

	secret := hail.NewSecret().Encode()
	endpoints := []alert.Endpoint{
		{Name: "all", URL: srv.URL + "/all", Format: alert.FormatStandard, Secret: secret, Enabled: true},
		{Name: "providers", URL: srv.URL + "/providers", Format: alert.FormatSlack, Events: []string{"provider.*"}, Enabled: true},
		{Name: "off", URL: srv.URL + "/off", Format: alert.FormatWeCom},
	}
	for i := range endpoints {
		if err := st.CreateAlertEndpoint(ctx, &endpoints[i]); err != nil {
			t.Fatal(err)
		}
	}
	n, err := alerts.New(db.Pool(), st, alerts.Config{
		Client: srv.Client(), TxOf: db.TxOf,
		Static: []alert.Endpoint{
			{Name: "Static", URL: srv.URL + "/static", Format: alert.FormatDingTalk, Enabled: true},
			{Name: "stale", URL: srv.URL + "/stale", Format: alert.FormatStandard, Secret: "nope"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Emit(ctx, alert.ProviderDisabledEvent("a", "401")); err != nil {
		t.Fatal(err)
	}
	once := alert.BudgetThresholdEvent("member:1", "alice", "month", "2026-12", 80, 80, 100)
	for range 2 {
		if err := n.Emit(ctx, once); err != nil {
			t.Fatal(err)
		}
	}
	d := n.Dispatcher()
	if err := d.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		done := len(got["/all"]) == 2 && len(got["/providers"]) == 1 && len(got["/static"]) == 2
		mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("delivered %v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := d.Shutdown(ctx); err != nil {
		t.Error(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got["/off"]) != 0 || len(got["/stale"]) != 0 || !strings.Contains(got["/providers"][0], "provider a disabled") {
		t.Errorf("delivered %v", got)
	}
	// The claim keeps a repeated threshold from going out again.
	if first, err := st.ClaimAlert(ctx, once.Once); err != nil || first {
		t.Errorf("claim %v %v", first, err)
	}
	if n, err := st.SweepAlertClaims(ctx, time.Now().Add(time.Hour)); err != nil || n == 0 {
		t.Errorf("swept %d %v", n, err)
	}
}
