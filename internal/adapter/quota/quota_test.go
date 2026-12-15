package quota

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/weir/internal/adapter/provider"
)

var now = time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC) // a Wednesday

func serve(t *testing.T, status int, body string) (*httptest.Server, *http.Request) {
	t.Helper()
	got := new(http.Request)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = *r.Clone(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func read(t *testing.T, src upstream.QuotaSource, body string) upstream.Quota {
	t.Helper()
	srv, req := serve(t, 200, body)
	q, err := Read(t.Context(), srv.Client(), src, srv.URL+"/x", "sk-1", now)
	if err != nil {
		t.Fatalf("%s: %v", src.Kind, err)
	}
	if q.ReadAt == nil || !q.ReadAt.Equal(now) {
		t.Errorf("read at %v", q.ReadAt)
	}
	if src.Auth == "" && req.Header.Get("Authorization") != "Bearer sk-1" {
		t.Errorf("%s: authorization %q", src.Kind, req.Header.Get("Authorization"))
	}
	return q
}

func TestDeepSeek(t *testing.T) {
	q := read(t, upstream.QuotaSource{Kind: upstream.QuotaDeepSeek},
		`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}`)
	if *q.Balance != 110 || q.Currency != "CNY" || !*q.Available {
		t.Errorf("%+v", q)
	}
	if spent, _ := q.Exhausted(now); spent {
		t.Error("exhausted")
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaDeepSeek}, `{"is_available":false,"balance_infos":[]}`)
	if spent, until := q.Exhausted(now); !spent || !until.IsZero() {
		t.Errorf("not available: %v %v", spent, until)
	}
}

func TestMoonshot(t *testing.T) {
	q := read(t, upstream.QuotaSource{Kind: upstream.QuotaMoonshot},
		`{"code":0,"data":{"available_balance":49.58894,"voucher_balance":46.58893,"cash_balance":3.00001},"scode":"0x0","status":true}`)
	if *q.Balance != 49.58894 || q.Currency != "CNY" {
		t.Errorf("%+v", q)
	}
	srv, _ := serve(t, 200, `{"code":0,"data":{"available_balance":0}}`)
	q, err := Read(t.Context(), srv.Client(), upstream.QuotaSource{Kind: upstream.QuotaMoonshot}, srv.URL+"/moonshot.ai/x", "k", now)
	if err != nil || q.Currency != "USD" {
		t.Errorf("international: %+v %v", q, err)
	}
	if spent, _ := q.Exhausted(now); !spent {
		t.Error("a zero balance is not exhausted")
	}
}

func TestOpenRouter(t *testing.T) {
	q := read(t, upstream.QuotaSource{Kind: upstream.QuotaOpenRouter}, `{"data":{"label":"sk-or-v1-0e6...1c96","limit":100,"limit_remaining":74.5,
		"limit_reset":"monthly","usage":25.5,"is_free_tier":false,
		"budgets":[{"scope":"workspace","limit_usd":50,"spend_usd":10,"reset_interval":"weekly","resets_at":"2026-12-21T00:00:00Z"},{"scope":"x","limit_usd":null}]}}`)
	if len(q.Windows) != 2 {
		t.Fatalf("windows %+v", q.Windows)
	}
	w := q.Windows[0]
	if w.Name != "monthly" || w.Used != 25.5 || w.Limit != 100 || !w.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) || w.Span != 30*86400 {
		t.Errorf("key window %+v", w)
	}
	b := q.Windows[1]
	if b.Name != "budget workspace" || b.Share() != 0.2 || b.ResetsAt.Day() != 21 || b.Span != 7*86400 {
		t.Errorf("budget %+v", b)
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaOpenRouter}, `{"data":{"limit":null,"limit_remaining":null,"limit_reset":null,"usage":3}}`)
	if len(q.Windows) != 0 {
		t.Errorf("unlimited key: %+v", q.Windows)
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaOpenRouter}, `{"data":{"limit":5,"limit_remaining":0,"limit_reset":null}}`)
	if spent, until := q.Exhausted(now); !spent || !until.IsZero() || q.Windows[0].Name != "total" {
		t.Errorf("spent total: %+v", q)
	}
}

func TestCalendarReset(t *testing.T) {
	for period, want := range map[string]time.Time{
		"daily":   time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		"weekly":  time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC),
		"monthly": time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		if got, ok := calendarReset(period, now); !ok || !got.Equal(want) {
			t.Errorf("%s: %v", period, got)
		}
	}
	if _, ok := calendarReset("yearly", now); ok {
		t.Error("yearly")
	}
}

func TestSiliconFlow(t *testing.T) {
	q := read(t, upstream.QuotaSource{Kind: upstream.QuotaSiliconFlow},
		`{"code":20000,"message":"OK","status":true,"data":{"id":"u","balance":"0.88","chargeBalance":"88.00","totalBalance":"88.88"}}`)
	if *q.Balance != 88.88 {
		t.Errorf("%+v", q)
	}
}

func TestMiniMax(t *testing.T) {
	end := now.Add(2 * time.Hour).UnixMilli()
	week := now.Add(72 * time.Hour).UnixMilli()
	body := func(status int) string {
		b, _ := json.Marshal(map[string]any{
			"model_remains": []any{map[string]any{"model_name": "general",
				"current_interval_used_percent": "8%", "current_interval_total_percent": "100%", "current_interval_status": status,
				"end_time": end, "remains_time": 7200000,
				"current_weekly_used_percent": "19%", "current_weekly_total_percent": "100%", "current_weekly_status": 3,
				"weekly_end_time": week}},
			"base_resp": map[string]any{"status_code": 0, "status_msg": "success"}})
		return string(b)
	}
	q := read(t, upstream.QuotaSource{Kind: upstream.QuotaMiniMax}, body(1))
	if len(q.Windows) != 1 || q.Windows[0].Name != "5h" || q.Windows[0].Used != 8 || q.Windows[0].ResetsAt.UnixMilli() != end {
		t.Errorf("%+v", q.Windows)
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaMiniMax}, body(2))
	if spent, until := q.Exhausted(now); !spent || until.UnixMilli() != end {
		t.Errorf("exhausted: %v %v", spent, until)
	}
	srv, _ := serve(t, 200, `{"model_remains":[],"base_resp":{"status_code":1016,"status_msg":"invalid api key"}}`)
	if _, err := Read(t.Context(), srv.Client(), upstream.QuotaSource{Kind: upstream.QuotaMiniMax}, srv.URL, "k", now); err == nil || !strings.Contains(err.Error(), "1016") {
		t.Errorf("refused: %v", err)
	}
}

func TestSub2API(t *testing.T) {
	q := read(t, upstream.QuotaSource{Kind: upstream.QuotaSub2API}, `{"mode":"quota_limited","isValid":true,"status":"active",
		"quota":{"limit":100,"used":20,"remaining":80,"unit":"USD"},"remaining":80,"unit":"USD",
		"rate_limits":[{"window":"5h","limit":10,"used":10,"remaining":0,"window_start":"2026-12-16T08:00:00Z","reset_at":"2026-12-16T13:00:00Z"},
		{"window":"7d","limit":50,"used":5,"remaining":45,"window_start":null}]}`)
	if len(q.Windows) != 3 || q.Windows[1].Span != 5*3600 || q.Windows[2].ResetsAt != nil {
		t.Fatalf("%+v", q.Windows)
	}
	if spent, until := q.Exhausted(now); !spent || until.Hour() != 13 {
		t.Errorf("5h spent: %v %v", spent, until)
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaSub2API}, `{"mode":"unrestricted","isValid":true,"planName":"pro","unit":"USD",
		"subscription":{"daily_usage_usd":1,"weekly_usage_usd":2,"monthly_usage_usd":3,"daily_limit_usd":10,"weekly_limit_usd":null,
		"monthly_limit_usd":100,"weekly_window_start":"2026-12-14T00:00:00Z"}}`)
	if len(q.Windows) != 2 || q.Windows[0].Name != "day" || q.Windows[1].Name != "month" {
		t.Errorf("subscription %+v", q.Windows)
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaSub2API}, `{"mode":"unrestricted","isValid":true,"planName":"钱包余额","remaining":5,"balance":5,"unit":"USD"}`)
	if *q.Balance != 5 || q.Currency != "USD" {
		t.Errorf("wallet %+v", q)
	}
	q = read(t, upstream.QuotaSource{Kind: upstream.QuotaSub2API}, `{"mode":"quota_limited","isValid":false,"status":"quota_exhausted"}`)
	if spent, _ := q.Exhausted(now); !spent {
		t.Error("exhausted key")
	}
	srv, _ := serve(t, 200, `{"hello":1}`)
	if _, err := Read(t.Context(), srv.Client(), upstream.QuotaSource{Kind: upstream.QuotaSub2API}, srv.URL, "k", now); err == nil {
		t.Error("not sub2api accepted")
	}
}

func TestGeneric(t *testing.T) {
	src := upstream.QuotaSource{Kind: upstream.QuotaJSON, Auth: "x-api-key", Currency: "credits", Balance: "account.left",
		Windows: []upstream.QuotaPaths{
			{Name: "5h", Used: "rate_limits[window=5h].used", Limit: "rate_limits[window=5h].limit", Reset: "rate_limits[window=5h].reset_at"},
			{Name: "week", Remaining: "w.1", Limit: "w.0", Reset: "w.2"},
		}}
	srv, req := serve(t, 200, `{"rate_limits":[{"window":"1d"},{"window":"5h","used":"3","limit":12,"reset_at":1797400000}],
		"w":[100,40,1797400000000],"account":{"left":"7.5"}}`)
	q, err := Read(t.Context(), srv.Client(), src, srv.URL, "sk-2", now)
	if err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("X-Api-Key") != "sk-2" || req.Header.Get("Authorization") != "" {
		t.Errorf("headers %v", req.Header)
	}
	if len(q.Windows) != 2 || q.Windows[0].Used != 3 || q.Windows[0].Limit != 12 || q.Windows[0].ResetsAt.Unix() != 1797400000 ||
		q.Windows[1].Used != 60 || q.Windows[1].ResetsAt.Unix() != 1797400000 || *q.Balance != 7.5 || q.Currency != "credits" {
		t.Errorf("%+v", q)
	}
	for _, bad := range []upstream.QuotaSource{
		{Kind: upstream.QuotaJSON, Windows: []upstream.QuotaPaths{{Name: "x", Used: "nope", Limit: "w.0"}}},
		{Kind: upstream.QuotaJSON, Windows: []upstream.QuotaPaths{{Name: "x", Used: "w.0", Limit: "nope"}}},
		{Kind: upstream.QuotaJSON, Windows: []upstream.QuotaPaths{{Name: "x", Remaining: "nope", Limit: "w.0"}}},
		{Kind: upstream.QuotaJSON, Balance: "nope"},
		{Kind: "magic"},
	} {
		if _, err := Read(t.Context(), srv.Client(), bad, srv.URL, "", now); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestReadFailures(t *testing.T) {
	srv, _ := serve(t, 401, `{"error":"bad key"}`)
	if _, err := Read(t.Context(), srv.Client(), upstream.QuotaSource{Kind: upstream.QuotaDeepSeek}, srv.URL, "k", now); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("401: %v", err)
	}
	bad, _ := serve(t, 200, `not json`)
	for _, k := range []string{upstream.QuotaDeepSeek, upstream.QuotaMoonshot, upstream.QuotaOpenRouter, upstream.QuotaSiliconFlow, upstream.QuotaMiniMax, upstream.QuotaSub2API, upstream.QuotaJSON} {
		if _, err := Read(t.Context(), bad.Client(), upstream.QuotaSource{Kind: k}, bad.URL, "k", now); err == nil {
			t.Errorf("%s: garbage accepted", k)
		}
	}
	empty, _ := serve(t, 200, `{}`)
	for _, k := range []string{upstream.QuotaDeepSeek, upstream.QuotaMoonshot, upstream.QuotaOpenRouter, upstream.QuotaSiliconFlow, upstream.QuotaMiniMax} {
		if _, err := Read(t.Context(), empty.Client(), upstream.QuotaSource{Kind: k}, empty.URL, "k", now); err == nil {
			t.Errorf("%s: empty answer accepted", k)
		}
	}
	if _, err := Read(t.Context(), http.DefaultClient, upstream.QuotaSource{Kind: upstream.QuotaDeepSeek}, "http://127.0.0.1:1", "k", now); err == nil {
		t.Error("unreachable")
	}
	if _, err := Read(t.Context(), http.DefaultClient, upstream.QuotaSource{Kind: upstream.QuotaDeepSeek}, "::", "k", now); err == nil {
		t.Error("bad URL")
	}
}

func TestLookup(t *testing.T) {
	var doc any
	_ = json.Unmarshal([]byte(`{"a":{"b":[1,{"c":"x"}]},"l":[{"k":"v","n":2}]}`), &doc)
	for path, want := range map[string]any{
		"a.b.0": 1.0, "a.b.1.c": "x", "l[k=v].n": 2.0, "a.b.9": nil, "a.b.x": nil, "l[k=w].n": nil, "l[k=v": nil, "a.b.0.c": nil, "zz.y": nil,
	} {
		if got := Lookup(doc, path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestSource(t *testing.T) {
	eps := func(p *upstream.Provider) map[string]provider.Endpoint {
		e, err := provider.Endpoints(p)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	for _, tc := range []struct {
		p    upstream.Provider
		want string
	}{
		{upstream.Provider{Preset: "deepseek"}, "https://api.deepseek.com/user/balance"},
		{upstream.Provider{Preset: "moonshot"}, "https://api.moonshot.cn/v1/users/me/balance"},
		{upstream.Provider{Preset: "openrouter"}, "https://openrouter.ai/api/v1/key"},
		{upstream.Provider{Preset: "siliconflow"}, "https://api.siliconflow.cn/v1/user/info"},
		{upstream.Provider{Preset: "minimax", Quota: &upstream.QuotaSource{Kind: upstream.QuotaMiniMax}}, "https://api.minimax.cn/backend/account/token_plan/remains_percent"},
		{upstream.Provider{Preset: "minimax", Endpoints: map[string]string{"anthropic": "https://api.minimax.io/anthropic"}, Quota: &upstream.QuotaSource{Kind: upstream.QuotaMiniMax}},
			"https://api.minimax.io/backend/account/token_plan/remains_percent"},
		{upstream.Provider{Preset: "openai-compatible", Endpoints: map[string]string{"openai": "https://relay/v1"}, Quota: &upstream.QuotaSource{Kind: upstream.QuotaSub2API}}, "https://relay/v1/usage"},
		{upstream.Provider{Preset: "anthropic-compatible", Endpoints: map[string]string{"anthropic": "https://relay"}, Quota: &upstream.QuotaSource{Kind: upstream.QuotaSub2API}}, "https://relay/v1/usage"},
		{upstream.Provider{Preset: "deepseek", Quota: &upstream.QuotaSource{Kind: upstream.QuotaJSON, URL: "https://x/usage"}}, "https://x/usage"},
		{upstream.Provider{Preset: "deepseek", Quota: &upstream.QuotaSource{Kind: upstream.QuotaOff}}, ""},
		{upstream.Provider{Preset: "anthropic"}, ""},
		{upstream.Provider{Preset: "anthropic", Quota: &upstream.QuotaSource{Kind: upstream.QuotaDeepSeek}}, ""},
		{upstream.Provider{Preset: "anthropic", Quota: &upstream.QuotaSource{Kind: upstream.QuotaMoonshot}}, ""},
	} {
		_, u, ok := Source(&tc.p, eps(&tc.p))
		if u != tc.want || ok != (tc.want != "") {
			t.Errorf("%s %+v: %q %v", tc.p.Preset, tc.p.Quota, u, ok)
		}
	}
}
