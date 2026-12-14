package alerts

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/hail"
	"github.com/luminyra/hail/bot"
	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/domain/core"
)

func TestRender(t *testing.T) {
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	e := ProviderDisabledEvent("anthropic", "401")
	for f, want := range map[core.AlertFormat]string{
		core.FormatStandard: `{"data":{"provider":"anthropic","reason":"401"},"timestamp":"2026-12-14T10:00:00Z","type":"provider.disabled"}`,
		core.FormatFeishu:   `"title":{"content":"[weir] Provider disabled","tag":"plain_text"}`,
		core.FormatWeCom:    `"content":"**[weir] Provider disabled**`,
		core.FormatDingTalk: `"title":"[weir] Provider disabled"`,
		core.FormatSlack:    `"text":"[weir] Provider disabled: provider anthropic disabled: 401"`,
	} {
		ev, err := bot.Event("t", bot.Format(f), e.alert(at))
		if err != nil || !strings.Contains(string(ev.Payload), want) || ev.Type != ProviderDisabled {
			t.Errorf("%s: %s %v", f, ev.Payload, err)
		}
		if f != core.FormatStandard && !strings.Contains(string(ev.Payload), "provider anthropic disabled: 401") {
			t.Errorf("%s: no text: %s", f, ev.Payload)
		}
	}
	if got, _ := bot.Render(bot.Feishu, e.alert(at)); !strings.Contains(string(got), `"template":"red"`) {
		t.Errorf("severity: %s", got)
	}
	if got, _ := bot.Render(bot.Feishu, ProviderRecoveredEvent("a").alert(at)); !strings.Contains(string(got), `"template":"green"`) {
		t.Errorf("resolved: %s", got)
	}
	if got := (Event{Type: "x", Title: "Custom"}).alert(at); got.Title != "Custom" || got.Source != "weir" {
		t.Errorf("%+v", got)
	}
	if got, _ := bot.Render(bot.Standard, Event{Type: Test}.alert(at)); !strings.Contains(string(got), `"data":{}`) {
		t.Errorf("empty data: %s", got)
	}
}

func TestEvents(t *testing.T) {
	b := BudgetThresholdEvent("member:1", "alice", "month", "2026-12", 80, 80*toll.Cent, toll.Dollar)
	if b.Once != "budget|member:1|month|2026-12|80" || !strings.Contains(b.Text, "alice (member:1) has spent 80% of its month budget") {
		t.Errorf("%+v", b)
	}
	if b := BudgetThresholdEvent("key:k", "", "5h0m0s", "p", 100, 0, 1); !strings.HasPrefix(b.Text, "key:k has") {
		t.Errorf("%s", b.Text)
	}
	exp := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	k := KeyExpiringEvent("kid", "ci", "alice", exp)
	if !strings.Contains(k.Text, "ci (kid) of alice expires at 2026-12-20T00:00:00Z") || k.Once == "" {
		t.Errorf("%+v", k)
	}
	if k := KeyExpiringEvent("kid", "", "alice", exp); !strings.Contains(k.Text, "key kid of") {
		t.Errorf("%s", k.Text)
	}
	if r := ProviderRecoveredEvent("a"); r.Type != ProviderRecovered {
		t.Errorf("%+v", r)
	}
	if c := CatalogChangedEvent("litellm: 1 new (m)", map[string]any{"x": 1}); c.Type != CatalogChanged || c.Text != "model catalog changed: litellm: 1 new (m)" {
		t.Errorf("%+v", c)
	}
	q := QuotaLowEvent("mm", "k1", "5h", 92, 92, 100, "%", &exp)
	if q.Type != QuotaLow || q.Once != "quota|mm|k1|5h|"+strconv.FormatInt(exp.Unix(), 10) || !strings.Contains(q.Text, "renews at 2026-12-20T00:00:00Z") {
		t.Errorf("%+v", q)
	}
	if q := QuotaLowEvent("mm", "k1", "total", 95, 95, 100, "USD", nil); q.Once != "quota|mm|k1|total|none" {
		t.Errorf("%+v", q)
	}
	if b := BalanceLowEvent("ds", "default", 1.5, 10, "CNY", "2026-12-16"); b.Type != BalanceLow || b.Once != "balance|ds|default|2026-12-16" {
		t.Errorf("%+v", b)
	}
}

type received struct {
	mu   sync.Mutex
	reqs []*http.Request
	body [][]byte
}

func (r *received) handler(w http.ResponseWriter, req *http.Request) {
	b, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.body = append(r.body, b)
	r.mu.Unlock()
	if strings.Contains(req.URL.Path, "fail") {
		w.WriteHeader(500)
	}
	if strings.Contains(req.URL.Path, "refuse") {
		_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
	}
}

func TestSendTest(t *testing.T) {
	var got received
	srv := httptest.NewServer(http.HandlerFunc(got.handler))
	defer srv.Close()
	db, _ := sql.Open("pgx", "postgres://nowhere.invalid/x")
	defer db.Close()
	n, err := New(db, nil, Config{Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if n.Dispatcher() == nil {
		t.Fatal("no dispatcher")
	}
	secret := hail.NewSecret()
	for _, ep := range []core.AlertEndpoint{
		{Name: "std", URL: srv.URL + "/std", Format: core.FormatStandard, Secret: secret.Encode()},
		{Name: "ding", URL: srv.URL + "/ding?access_token=t", Format: core.FormatDingTalk, Secret: "S"},
		{Name: "fei", URL: srv.URL + "/fei", Format: core.FormatFeishu, Secret: "S"},
	} {
		if err := n.SendTest(t.Context(), ep); err != nil {
			t.Fatalf("%s: %v", ep.Name, err)
		}
	}
	if err := n.SendTest(t.Context(), core.AlertEndpoint{Name: "x", URL: srv.URL + "/fail", Format: core.FormatSlack}); err == nil {
		t.Error("a 500 passed")
	}
	if err := n.SendTest(t.Context(), core.AlertEndpoint{Name: "w", URL: srv.URL + "/refuse", Format: core.FormatWeCom}); err == nil || !strings.Contains(err.Error(), "93000") {
		t.Errorf("a WeCom refusal in a 200 passed: %v", err)
	}
	if err := n.SendTest(t.Context(), core.AlertEndpoint{Name: "s", URL: srv.URL + "/refuse", Format: core.FormatStandard, Secret: secret.Encode()}); err != nil {
		t.Errorf("a standard receiver's 200 failed: %v", err)
	}
	if err := hail.Verify(got.reqs[0].Header, got.body[0], secret); err != nil {
		t.Errorf("standard signature: %v", err)
	}
	if q := got.reqs[1].URL.Query(); q.Get("sign") == "" || q.Get("access_token") != "t" {
		t.Errorf("dingtalk query %v", q)
	}
	if !strings.Contains(string(got.body[2]), `"sign":`) {
		t.Errorf("feishu body %s", got.body[2])
	}
	// The private network switch builds its own client.
	if n, err := New(db, nil, Config{AllowPrivateNetworks: true}); err != nil || n.sender.Client == nil {
		t.Errorf("private networks: %v", err)
	}
	// An endpoint whose secret is unusable is refused before anything is
	// sent.
	if err := n.SendTest(t.Context(), core.AlertEndpoint{Name: "bad", URL: srv.URL + "/bad", Format: core.FormatStandard, Secret: "nope"}); !errors.Is(err, hail.ErrNoEndpoint) {
		t.Errorf("bad secret: %v", err)
	}
	if _, err := New(nil, nil, Config{}); err == nil {
		t.Error("nil database accepted")
	}
}

func TestClientFollowsNoRedirect(t *testing.T) {
	for _, private := range []bool{false, true} {
		c := client(private)
		if c.Transport == nil || c.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
			t.Errorf("private %v: %+v", private, c)
		}
	}
}
