package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/resil"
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
	poller := e.gw.NewQuotaPoller(QuotaOptions{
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

func TestQuotaDue(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	if !due(upstream.Quota{}, time.Hour, now) {
		t.Error("never read")
	}
	q := upstream.Quota{ReadAt: at(-time.Minute)}
	if due(q, time.Hour, now) || !due(q, time.Minute, now) {
		t.Error("by interval")
	}
	q.ErrorAt = at(-30 * time.Second)
	if due(q, time.Minute, now) {
		t.Error("a recent failure counts as a read")
	}
	q.Windows = []upstream.QuotaWindow{{Name: "5h", ResetsAt: at(-10 * time.Second)}}
	if !due(q, time.Hour, now) {
		t.Error("a window renewed since")
	}
}

func TestQuotaRankBreaksTiesByWeight(t *testing.T) {
	h, err := newHealth(resil.OutlierConfig[string]{}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	up := &Upstream{}
	cands := []candidate{{up: up, target: routing.Target{Model: "a"}}, {up: up, target: routing.Target{Model: "b"}}}
	group := func(i int) []candidate { return cands[i : i+1] }
	if got := h.byQuota(2, group, func(i int) int { return []int{1, 3}[i] }, time.Now(), func(n int) int { return n - 1 }); got != 1 {
		t.Errorf("tie by weight: %d", got)
	}
}
