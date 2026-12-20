package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// usages answers sub2api's /v1/usage for each key, and chat otherwise.
type usages struct {
	mu   sync.Mutex
	body map[string]string
	keys *byKey
}

func (u *usages) handle(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.URL.Path != "/v1/usage" {
		u.keys.handle(w, r, body)
		return
	}
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer sk-")
	u.mu.Lock()
	b, ok := u.body[key]
	u.mu.Unlock()
	if !ok {
		writeBody(w, 500, `{"error":"down"}`)
		return
	}
	writeBody(w, 200, b)
}

func (u *usages) set(key string, windows ...string) {
	u.mu.Lock()
	u.body[key] = `{"mode":"quota_limited","isValid":true,"status":"active","rate_limits":[` + strings.Join(windows, ",") + `]}`
	u.mu.Unlock()
}

func window(name string, used, limit int, reset time.Time) string {
	return fmt.Sprintf(`{"window":%q,"limit":%d,"used":%d,"reset_at":%q}`, name, limit, used, reset.UTC().Format(time.RFC3339))
}

func TestQuotaStrategyAndRest(t *testing.T) {
	u := &usages{body: map[string]string{}, keys: newByKey()}
	up := newFake(t, u.handle)
	p := pooled("pool", up.srv.URL, "k1", "k2", "k3")
	p.Quota = &upstream.QuotaSource{Kind: upstream.QuotaSub2API}
	other := newProvider("plain", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p, other}, []routing.Route{newRoute("m", routing.StrategyQuota, target("pool", "up-model", 0, 0))})
	now := e.clock.now()
	u.set("k1", window("5h", 10, 10, now.Add(time.Hour)))
	u.set("k2", window("7d", 10, 100, now.Add(48*time.Hour)), window("5h", 1, 10, now.Add(2*time.Hour)))
	u.set("k3", window("7d", 10, 100, now.Add(120*time.Hour)))

	var saved []upstream.Quota
	var reads int
	poller := e.gw.Router().NewQuotaPoller(inference.QuotaOptions{
		Save: func(_ context.Context, q upstream.Quota) error { saved = append(saved, q); return nil },
		Read: func(context.Context, upstream.QuotaSource, upstream.Quota, upstream.Quota) { reads++ },
	})
	if got := poller.Round(t.Context(), false); len(got) != 3 || len(saved) != 3 || reads != 3 {
		t.Fatalf("read %d, saved %d", len(got), len(saved))
	}
	if got := poller.Round(t.Context(), false); len(got) != 0 {
		t.Errorf("read again at once: %d", len(got))
	}
	cred := func() string {
		t.Helper()
		r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
		if r.status != 200 {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
		return e.rec.last(t).Credential
	}
	// k1 rests; of the others, k2's week renews first.
	if c := cred(); c != "k2" {
		t.Errorf("chose %s", c)
	}
	list := e.gw.Quotas("pool")
	if len(list) != 3 || !list[0].Exhausted || list[0].RestsUntil == nil || list[1].Exhausted || list[0].Source != upstream.QuotaSub2API {
		t.Errorf("quotas %+v", list)
	}
	if len(e.gw.Quotas("")) != 3 || len(e.gw.Quotas("plain")) != 0 {
		t.Error("quotas of every provider")
	}
	st, _ := e.gw.RouteStatus("m")
	if st[0].Available || st[0].CoolingUntil == nil || !st[0].RateLimited {
		t.Errorf("status of a resting credential: %+v", st[0])
	}

	// k2 nearly spent goes behind k3.
	u.set("k2", window("7d", 95, 100, now.Add(48*time.Hour)))
	poller.ReadProvider(t.Context(), "pool")
	if c := cred(); c != "k3" {
		t.Errorf("chose %s after k2 ran low", c)
	}
	// Every allowance spent: 429 until the first renews.
	u.set("k2", window("7d", 100, 100, now.Add(48*time.Hour)))
	u.set("k3", window("7d", 100, 100, now.Add(120*time.Hour)))
	poller.ReadProvider(t.Context(), "pool")
	r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m"))
	if r.status != 429 || r.header.Get("Retry-After") != "3600" {
		t.Errorf("all spent: %d %s %q", r.status, r.body, r.header.Get("Retry-After"))
	}
	// k1's five hours renew: it serves before the next read.
	e.clock.advance(time.Hour)
	if c := cred(); c != "k1" {
		t.Errorf("chose %s after the renewal", c)
	}
	// The renewal makes k1 due; a failed read keeps its windows but
	// no longer steers routing.
	u.mu.Lock()
	delete(u.body, "k3")
	u.mu.Unlock()
	e.clock.advance(10 * time.Minute)
	got := poller.Round(t.Context(), false)
	var k3 upstream.Quota
	for _, q := range got {
		if q.Credential == "k3" {
			k3 = q
		}
	}
	if k3.Error == "" || k3.ErrorAt == nil || len(k3.Windows) != 1 || k3.Known() {
		t.Errorf("failed read %+v", k3)
	}
	e.data.Providers[0].Credentials[0].Disabled = true
	e.apply()
	if c := cred(); c != "k3" {
		t.Errorf("chose %s with k3 unknown", c)
	}
}

// spendSums answers the poller's spending sums from a fixed total.
type spendSums struct {
	mu    sync.Mutex
	total toll.Amount
	from  time.Time
}

func (s *spendSums) CredentialSpend(_ context.Context, _, _ string, from time.Time, _ time.Duration, n int) ([]toll.Amount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.from = from
	out := make([]toll.Amount, n)
	out[0] = s.total
	return out, nil
}

func TestManualBalance(t *testing.T) {
	up := newFake(t, openAIUpstream)
	p := newProvider("oa", "openai-compatible", map[string]string{"openai": up.srv.URL + "/v1"})
	p.Credential = ""
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	p.Credentials = []upstream.Credential{
		{ID: uuid.NewV7(), ProviderID: p.ID, Label: "usd", Secret: "sk-1", Balance: &upstream.Balance{Amount: "20", Currency: "USD", Low: "15", Since: since}},
		{ID: uuid.NewV7(), ProviderID: p.ID, Label: "cny", Secret: "sk-2", Balance: &upstream.Balance{Amount: "100", Currency: "CNY", Since: since}},
		{ID: uuid.NewV7(), ProviderID: p.ID, Label: "none", Secret: "sk-3"},
	}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("m", routing.StrategyPriority, target("oa", "up-model", 0, 0))})
	sums := &spendSums{total: 10 * toll.Dollar}
	var low []float64
	poller := e.gw.Router().NewQuotaPoller(inference.QuotaOptions{
		Spend: sums, CNYPerUSD: func() float64 { return 7 },
		Read: func(_ context.Context, _ upstream.QuotaSource, _, cur upstream.Quota) {
			if cur.LowBalance != nil && *cur.Balance < *cur.LowBalance {
				low = append(low, *cur.Balance)
			}
		},
	})
	got := poller.Round(t.Context(), false)
	if len(got) != 2 {
		t.Fatalf("read %d quotas, want the two with a balance", len(got))
	}
	by := map[string]upstream.Quota{}
	for _, q := range got {
		by[q.Credential] = q
	}
	if q := by["usd"]; q.Balance == nil || *q.Balance != 10 || q.Currency != "USD" || !q.Estimated || !q.Known() || q.LowBalance == nil || *q.LowBalance != 15 {
		t.Errorf("usd %+v", q)
	}
	if q := by["cny"]; q.Balance == nil || *q.Balance != 30 || q.Currency != "CNY" || q.LowBalance != nil {
		t.Errorf("cny %+v", q)
	}
	if !sums.from.Equal(since) || len(low) != 1 || low[0] != 10 {
		t.Errorf("summed from %v, low alerts %v", sums.from, low)
	}
	// An estimated balance spent does not rest the credential.
	sums.total = 50 * toll.Dollar
	poller.Round(t.Context(), false)
	if q := e.gw.Quotas("oa"); len(q) != 2 || q[0].Source != inference.QuotaManual || q[0].Exhausted || *q[0].Balance != -30 {
		t.Errorf("quotas %+v", q)
	}
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "m")); r.status != 200 {
		t.Errorf("an estimate rested the credential: %d %s", r.status, r.body)
	}
}
