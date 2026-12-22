package alerts

import (
	"database/sql"
	"errors"
	"fmt"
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
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/toll"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/luminyra/weir/internal/domain/alert"
)

func TestRender(t *testing.T) {
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	e := alert.ProviderDisabledEvent("anthropic", "401")
	for f, want := range map[alert.Format]string{
		alert.FormatStandard: `{"data":{"provider":"anthropic","reason":"401"},"timestamp":"2026-12-14T10:00:00Z","type":"provider.disabled"}`,
		alert.FormatFeishu:   `"title":{"content":"[weir] Provider disabled","tag":"plain_text"}`,
		alert.FormatWeCom:    `"content":"**[weir] Provider disabled**`,
		alert.FormatDingTalk: `"title":"[weir] Provider disabled"`,
		alert.FormatSlack:    `"text":"[weir] Provider disabled: provider anthropic disabled: 401"`,
	} {
		ev, err := bot.Event("t", bot.Format(f), toBot(e, at))
		if err != nil || !strings.Contains(string(ev.Payload), want) || ev.Type != alert.ProviderDisabled {
			t.Errorf("%s: %s %v", f, ev.Payload, err)
		}
		if f != alert.FormatStandard && !strings.Contains(string(ev.Payload), "provider anthropic disabled: 401") {
			t.Errorf("%s: no text: %s", f, ev.Payload)
		}
	}
	if got, _ := bot.Render(bot.Feishu, toBot(e, at)); !strings.Contains(string(got), `"template":"red"`) {
		t.Errorf("severity: %s", got)
	}
	if got, _ := bot.Render(bot.Feishu, toBot(alert.ProviderRecoveredEvent("a"), at)); !strings.Contains(string(got), `"template":"green"`) {
		t.Errorf("resolved: %s", got)
	}
	if got := toBot(alert.Event{Type: "x", Title: "Custom"}, at); got.Title != "Custom" || got.Source != "weir" {
		t.Errorf("%+v", got)
	}
	if got, _ := bot.Render(bot.Standard, toBot(alert.Event{Type: alert.Test}, at)); !strings.Contains(string(got), `"data":{}`) {
		t.Errorf("empty data: %s", got)
	}
}

func TestEvents(t *testing.T) {
	b := alert.BudgetThresholdEvent("member:1", "alice", "month", "2026-12", 80, 80*toll.Cent, toll.Dollar)
	if b.Once != "budget|member:1|month|2026-12|80" || !strings.Contains(b.Text, "alice (member:1) has spent 80% of its month budget") {
		t.Errorf("%+v", b)
	}
	if b := alert.BudgetThresholdEvent("key:k", "", "5h0m0s", "p", 100, 0, 1); !strings.HasPrefix(b.Text, "key:k has") {
		t.Errorf("%s", b.Text)
	}
	exp := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	k := alert.KeyExpiringEvent("kid", "ci", "alice", exp)
	if !strings.Contains(k.Text, "ci (kid) of alice expires at 2026-12-20T00:00:00Z") || k.Once == "" {
		t.Errorf("%+v", k)
	}
	if k := alert.KeyExpiringEvent("kid", "", "alice", exp); !strings.Contains(k.Text, "key kid of") {
		t.Errorf("%s", k.Text)
	}
	if r := alert.ProviderRecoveredEvent("a"); r.Type != alert.ProviderRecovered {
		t.Errorf("%+v", r)
	}
	if c := alert.CatalogChangedEvent("litellm: 1 new (m)", map[string]any{"x": 1}); c.Type != alert.CatalogChanged || c.Text != "model catalog changed: litellm: 1 new (m)" {
		t.Errorf("%+v", c)
	}
	q := alert.QuotaLowEvent("mm", "k1", "5h", 92, 92, 100, "%", &exp)
	if q.Type != alert.QuotaLow || q.Once != "quota|mm|k1|5h|"+strconv.FormatInt(exp.Unix(), 10) || !strings.Contains(q.Text, "renews at 2026-12-20T00:00:00Z") {
		t.Errorf("%+v", q)
	}
	if q := alert.QuotaLowEvent("mm", "k1", "total", 95, 95, 100, "USD", nil); q.Once != "quota|mm|k1|total|none" {
		t.Errorf("%+v", q)
	}
	if b := alert.BalanceLowEvent("ds", "default", 1.5, 10, "CNY", true, "2026-12-16"); b.Type != alert.BalanceLow || b.Once != "balance|ds|default|2026-12-16" || !strings.Contains(b.Text, "estimated") {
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
	for _, ep := range []alert.Endpoint{
		{Name: "std", URL: srv.URL + "/std", Format: alert.FormatStandard, Secret: secret.Encode()},
		{Name: "ding", URL: srv.URL + "/ding?access_token=t", Format: alert.FormatDingTalk, Secret: "S"},
		{Name: "fei", URL: srv.URL + "/fei", Format: alert.FormatFeishu, Secret: "S"},
	} {
		if err := n.SendTest(t.Context(), ep); err != nil {
			t.Fatalf("%s: %v", ep.Name, err)
		}
	}
	if err := n.SendTest(t.Context(), alert.Endpoint{Name: "x", URL: srv.URL + "/fail", Format: alert.FormatSlack}); err == nil {
		t.Error("a 500 passed")
	}
	if err := n.SendTest(t.Context(), alert.Endpoint{Name: "w", URL: srv.URL + "/refuse", Format: alert.FormatWeCom}); err == nil || !strings.Contains(err.Error(), "93000") {
		t.Errorf("a WeCom refusal in a 200 passed: %v", err)
	}
	if err := n.SendTest(t.Context(), alert.Endpoint{Name: "s", URL: srv.URL + "/refuse", Format: alert.FormatStandard, Secret: secret.Encode()}); err != nil {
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
	if err := n.SendTest(t.Context(), alert.Endpoint{Name: "bad", URL: srv.URL + "/bad", Format: alert.FormatStandard, Secret: "nope"}); !errors.Is(err, hail.ErrNoEndpoint) {
		t.Errorf("bad secret: %v", err)
	}
	if _, err := New(nil, nil, Config{}); err == nil {
		t.Error("nil database accepted")
	}
}

// The path or query of a chat webhook is its secret, so no span has it.
func TestSpansKeepWebhookSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	db, _ := sql.Open("pgx", "postgres://nowhere.invalid/x")
	defer db.Close()
	spans := tracetest.NewSpanRecorder()
	ins := telemetry.New(telemetry.WithTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))))
	n, err := New(db, nil, Config{AllowPrivateNetworks: true, Telemetry: ins})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.SendTest(t.Context(), alert.Endpoint{Name: "ding", URL: srv.URL + "/s3cret?access_token=s3cret", Format: alert.FormatDingTalk}); err != nil {
		t.Fatal(err)
	}
	for _, s := range spans.Ended() {
		if text := fmt.Sprint(s.Name(), s.Attributes()); strings.Contains(text, "s3cret") {
			t.Errorf("span %s", text)
		}
	}
}

func TestClientFollowsNoRedirect(t *testing.T) {
	for _, private := range []bool{false, true} {
		c, err := client(private)
		if err != nil {
			t.Fatal(err)
		}
		if c.Transport == nil || c.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
			t.Errorf("private %v: %+v", private, c)
		}
	}
}
