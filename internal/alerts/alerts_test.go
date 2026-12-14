package alerts

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/hail"
	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/domain/core"
)

func TestRender(t *testing.T) {
	at := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	e := ProviderDisabledEvent("anthropic", "401")
	for f, want := range map[core.AlertFormat]string{
		core.FormatStandard: `{"data":{"provider":"anthropic","reason":"401"},"timestamp":"2026-12-14T10:00:00Z","type":"provider.disabled"}`,
		core.FormatFeishu:   `{"content":{"text":"[weir] provider anthropic disabled: 401"},"msg_type":"text"}`,
		core.FormatWeCom:    `{"msgtype":"text","text":{"content":"[weir] provider anthropic disabled: 401"}}`,
		core.FormatDingTalk: `{"msgtype":"text","text":{"content":"[weir] provider anthropic disabled: 401"}}`,
		core.FormatSlack:    `{"text":"[weir] provider anthropic disabled: 401"}`,
	} {
		got, err := Render(f, e, at)
		if err != nil || string(got) != want {
			t.Errorf("%s: %s %v", f, got, err)
		}
	}
	if _, err := Render("fax", e, at); err == nil {
		t.Error("unknown format rendered")
	}
	if got, _ := Render(core.FormatStandard, Event{Type: Test}, at); !strings.Contains(string(got), `"data":{}`) {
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

func TestSigning(t *testing.T) {
	now := time.UnixMilli(1765706400123)
	u := signDingTalk("https://oapi.dingtalk.com/robot/send?access_token=t", "SEC", now)
	parsed, _ := url.Parse(u)
	q := parsed.Query()
	mac := hmac.New(sha256.New, []byte("SEC"))
	mac.Write([]byte("1765706400123\nSEC"))
	if q.Get("access_token") != "t" || q.Get("timestamp") != "1765706400123" || q.Get("sign") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Errorf("dingtalk %s", u)
	}
	if got := signDingTalk("://bad", "s", now); got != "://bad" {
		t.Errorf("bad URL %s", got)
	}

	body, err := signFeishu([]byte(`{"msg_type":"text"}`), "SEC", now)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	_ = json.Unmarshal(body, &m)
	mac = hmac.New(sha256.New, []byte("1765706400\nSEC"))
	if m["timestamp"] != "1765706400" || m["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) || m["msg_type"] != "text" {
		t.Errorf("feishu %s", body)
	}
	if _, err := signFeishu([]byte(`[`), "s", now); err == nil {
		t.Error("bad payload signed")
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
	if _, err := New(nil, nil, Config{}); err == nil {
		t.Error("nil database accepted")
	}
}

func TestChatAccept(t *testing.T) {
	for body, ok := range map[string]bool{
		`{"code":0,"msg":"success","data":{}}`:       true,
		`{"StatusCode":0,"StatusMessage":"success"}`: true,
		`{"errcode":0,"errmsg":"ok"}`:                true,
		`ok`:                                         true,
		``:                                           true,
		`{"code":19021,"msg":"sign match fail or timestamp is not within one hour from current time"}`: false,
		`{"StatusCode":9499,"StatusMessage":"Bad Request"}`:                                            false,
		`{"errcode":310000,"errmsg":"sign not match"}`:                                                 false,
		`{"errcode":93000,"errmsg":"invalid webhook url"}`:                                             false,
	} {
		err := chatAccept(nil, []byte(body))
		if (err == nil) != ok {
			t.Errorf("chatAccept(%s) = %v, want ok=%v", body, err, ok)
		}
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
