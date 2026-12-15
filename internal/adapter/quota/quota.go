// Package quota reads what a provider's credentials have left: balances
// from the vendors' documented endpoints, the allowance windows of plans
// such as MiniMax's, a sub2api relay's usage endpoint, and any JSON
// endpoint through configured paths.
package quota

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/weir/internal/adapter/provider"
)

// maxBody caps an answer.
const maxBody = 1 << 20

// Source resolves the quota source of a provider: its own, else the one
// its preset declares, with the URL to read. ok is false when it has none
// or it is turned off.
func Source(p *upstream.Provider, eps map[string]provider.Endpoint) (src upstream.QuotaSource, u string, ok bool) {
	switch {
	case p.Quota != nil:
		src = *p.Quota
	default:
		pre, found := provider.LookupPreset(p.Preset)
		if !found || pre.Quota == "" {
			return src, "", false
		}
		src = upstream.QuotaSource{Kind: pre.Quota}
	}
	if src.Kind == upstream.QuotaOff || src.Kind == "" {
		return src, "", false
	}
	if src.URL != "" {
		return src, src.URL, true
	}
	u = defaultURL(src.Kind, eps)
	return src, u, u != ""
}

// defaultURL is a reader's endpoint for a provider, from the base URL of
// its OpenAI endpoint (Anthropic's for a relay without one).
func defaultURL(kind string, eps map[string]provider.Endpoint) string {
	base := ""
	if e, ok := eps[upstream.DialectOpenAI]; ok {
		base = e.Base
	}
	switch kind {
	case upstream.QuotaDeepSeek:
		if base == "" {
			return ""
		}
		// The balance is at the API's root, beside /v1.
		return strings.TrimSuffix(base, "/v1") + "/user/balance"
	case upstream.QuotaMoonshot:
		return suffix(base, "/users/me/balance")
	case upstream.QuotaOpenRouter:
		return suffix(base, "/key")
	case upstream.QuotaSiliconFlow:
		return suffix(base, "/user/info")
	case upstream.QuotaMiniMax:
		host := "api.minimax.cn"
		for _, e := range eps {
			if u, err := url.Parse(e.Base); err == nil && strings.HasSuffix(u.Hostname(), "minimax.io") {
				host = "api.minimax.io"
			}
		}
		return "https://" + host + "/backend/account/token_plan/remains_percent"
	case upstream.QuotaSub2API:
		if base != "" {
			return base + "/usage"
		}
		if e, ok := eps[upstream.DialectAnthropic]; ok {
			return e.Base + "/v1/usage"
		}
	}
	return ""
}

func suffix(base, path string) string {
	if base == "" {
		return ""
	}
	return base + path
}

// Read reads one credential's quota at u with its secret, at now. The
// result's ReadAt is set; its IDs and names are the caller's to set.
func Read(ctx context.Context, client *http.Client, src upstream.QuotaSource, u, secret string, now time.Time) (upstream.Quota, error) {
	data, err := fetch(ctx, client, src, u, secret)
	if err != nil {
		return upstream.Quota{}, err
	}
	var q upstream.Quota
	switch src.Kind {
	case upstream.QuotaDeepSeek:
		err = deepSeek(data, &q)
	case upstream.QuotaMoonshot:
		err = moonshot(data, u, &q)
	case upstream.QuotaOpenRouter:
		err = openRouter(data, now, &q)
	case upstream.QuotaSiliconFlow:
		err = siliconFlow(data, &q)
	case upstream.QuotaMiniMax:
		err = miniMax(data, &q)
	case upstream.QuotaSub2API:
		err = sub2api(data, &q)
	case upstream.QuotaJSON:
		err = generic(data, src, &q)
	default:
		err = fmt.Errorf("unknown quota reader %q", src.Kind)
	}
	if err != nil {
		return upstream.Quota{}, err
	}
	if q.Currency == "" {
		q.Currency = src.Currency
	}
	at := now
	q.ReadAt = &at
	return q, nil
}

func fetch(ctx context.Context, client *http.Client, src upstream.QuotaSource, u, secret string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if secret != "" {
		switch src.Auth {
		case "none":
		case "x-api-key":
			req.Header.Set("X-Api-Key", secret)
		default:
			req.Header.Set("Authorization", "Bearer "+secret)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, snippet(data))
	}
	return data, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// number reads a JSON number, or a string holding one, possibly with a
// percent sign.
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(x), "%")), 64)
		return f, err == nil
	}
	return 0, false
}

// instant reads an RFC 3339 time, or Unix seconds or milliseconds.
func instant(v any) (time.Time, bool) {
	if s, ok := v.(string); ok {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, true
		}
	}
	f, ok := number(v)
	if !ok || f <= 0 {
		return time.Time{}, false
	}
	if f > 1e12 {
		return time.UnixMilli(int64(f)).UTC(), true
	}
	return time.Unix(int64(f), 0).UTC(), true
}

//go:fix inline
func ptr[T any](v T) *T { return new(v) }

// deepSeek reads GET /user/balance:
// https://api-docs.deepseek.com/api/get-user-balance
func deepSeek(data []byte, q *upstream.Quota) error {
	var a struct {
		IsAvailable  *bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	q.Available = a.IsAvailable
	if len(a.BalanceInfos) > 0 {
		b := a.BalanceInfos[0]
		if f, ok := number(b.TotalBalance); ok {
			q.Balance, q.Currency = new(f), b.Currency
		}
	}
	if q.Available == nil && q.Balance == nil {
		return errors.New("the answer has no balance")
	}
	return nil
}

// moonshot reads GET /v1/users/me/balance, in yuan on api.moonshot.cn and
// dollars on api.moonshot.ai: https://platform.moonshot.cn/docs/api/balance
func moonshot(data []byte, u string, q *upstream.Quota) error {
	var a struct {
		Code *int `json:"code"`
		Data *struct {
			AvailableBalance float64 `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if a.Code != nil && *a.Code != 0 || a.Data == nil {
		return fmt.Errorf("the answer has no balance: %s", snippet(data))
	}
	q.Balance, q.Currency = new(a.Data.AvailableBalance), "CNY"
	if strings.Contains(u, "moonshot.ai") {
		q.Currency = "USD"
	}
	return nil
}

// openRouter reads GET /api/v1/key, the key's own credit limit and the
// budgets that apply to it:
// https://openrouter.ai/docs/api-reference/api-keys/get-current-key
func openRouter(data []byte, now time.Time, q *upstream.Quota) error {
	var a struct {
		Data *struct {
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
			LimitReset     *string  `json:"limit_reset"`
			Budgets        []struct {
				Scope         string   `json:"scope"`
				LimitUSD      *float64 `json:"limit_usd"`
				SpendUSD      float64  `json:"spend_usd"`
				ResetInterval *string  `json:"reset_interval"`
				ResetsAt      *string  `json:"resets_at"`
			} `json:"budgets"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if a.Data == nil {
		return fmt.Errorf("the answer has no data: %s", snippet(data))
	}
	d := a.Data
	if d.Limit != nil && *d.Limit > 0 {
		w := upstream.QuotaWindow{Name: "total", Limit: *d.Limit, Unit: "USD"}
		if d.LimitRemaining != nil {
			w.Used = max(*d.Limit-*d.LimitRemaining, 0)
		}
		if d.LimitReset != nil && *d.LimitReset != "" {
			w.Name = *d.LimitReset
			if t, ok := calendarReset(*d.LimitReset, now); ok {
				w.ResetsAt = &t
			}
			w.Span = int64(upstream.SpanOf(w.Name) / time.Second)
		}
		q.Windows = append(q.Windows, w)
	}
	for _, b := range d.Budgets {
		if b.LimitUSD == nil || *b.LimitUSD <= 0 {
			continue
		}
		w := upstream.QuotaWindow{Name: "budget " + b.Scope, Used: b.SpendUSD, Limit: *b.LimitUSD, Unit: "USD"}
		if b.ResetsAt != nil {
			if t, ok := instant(*b.ResetsAt); ok {
				w.ResetsAt = &t
			}
		}
		if b.ResetInterval != nil {
			w.Span = int64(upstream.SpanOf(*b.ResetInterval) / time.Second)
		}
		q.Windows = append(q.Windows, w)
	}
	return nil
}

// calendarReset is when a UTC day, week (from Monday) or month that now
// falls in ends, as OpenRouter counts its daily, weekly and monthly
// usage.
func calendarReset(period string, now time.Time) (time.Time, bool) {
	t := now.UTC()
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case "daily", "day":
		return day.AddDate(0, 0, 1), true
	case "weekly", "week":
		offset := (int(t.Weekday()) + 6) % 7 // days since Monday
		return day.AddDate(0, 0, 7-offset), true
	case "monthly", "month":
		return time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC), true
	}
	return time.Time{}, false
}

// siliconFlow reads GET /v1/user/info:
// https://docs.siliconflow.com/en/api-reference/userinfo/get-user-info
func siliconFlow(data []byte, q *upstream.Quota) error {
	var a struct {
		Data *struct {
			TotalBalance any `json:"totalBalance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if a.Data == nil {
		return fmt.Errorf("the answer has no data: %s", snippet(data))
	}
	f, ok := number(a.Data.TotalBalance)
	if !ok {
		return errors.New("the answer has no totalBalance")
	}
	q.Balance = &f
	return nil
}

// miniMax reads the Token Plan's five-hour and weekly windows, as shares:
// https://platform.minimax.io/docs/m-plan/usage-rules
func miniMax(data []byte, q *upstream.Quota) error {
	var a struct {
		ModelRemains []struct {
			ModelName      string `json:"model_name"`
			IntervalUsed   string `json:"current_interval_used_percent"`
			IntervalTotal  string `json:"current_interval_total_percent"`
			IntervalStatus int    `json:"current_interval_status"`
			EndTime        int64  `json:"end_time"`
			WeeklyUsed     string `json:"current_weekly_used_percent"`
			WeeklyTotal    string `json:"current_weekly_total_percent"`
			WeeklyStatus   int    `json:"current_weekly_status"`
			WeeklyEndTime  int64  `json:"weekly_end_time"`
		} `json:"model_remains"`
		BaseResp struct {
			StatusCode int    `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if a.BaseResp.StatusCode != 0 {
		return fmt.Errorf("status code %d: %s", a.BaseResp.StatusCode, a.BaseResp.StatusMsg)
	}
	if len(a.ModelRemains) == 0 {
		return errors.New("the answer has no model_remains")
	}
	m := a.ModelRemains[0]
	add := func(name string, span time.Duration, used, total string, status int, end int64) {
		if status == 3 { // no limit
			return
		}
		u, _ := number(used)
		l, ok := number(total)
		if !ok || l <= 0 {
			l = 100
		}
		if status == 2 {
			u = max(u, l)
		}
		w := upstream.QuotaWindow{Name: name, Used: u, Limit: l, Unit: "%", Span: int64(span / time.Second)}
		if end > 0 {
			t := time.UnixMilli(end).UTC()
			w.ResetsAt = &t
		}
		q.Windows = append(q.Windows, w)
	}
	add("5h", 5*time.Hour, m.IntervalUsed, m.IntervalTotal, m.IntervalStatus, m.EndTime)
	add("week", 7*24*time.Hour, m.WeeklyUsed, m.WeeklyTotal, m.WeeklyStatus, m.WeeklyEndTime)
	return nil
}

// sub2api reads a sub2api relay's GET /v1/usage for a key: its quota and
// 5-hour, daily and weekly limits, a subscription's limits, or a wallet
// balance (github.com/Wei-Shaw/sub2api, backend/internal/handler/
// gateway_handler.go).
func sub2api(data []byte, q *upstream.Quota) error {
	var a struct {
		Mode    string   `json:"mode"`
		IsValid *bool    `json:"isValid"`
		Status  string   `json:"status"`
		Unit    string   `json:"unit"`
		Balance *float64 `json:"balance"`
		Quota   *struct {
			Limit float64 `json:"limit"`
			Used  float64 `json:"used"`
		} `json:"quota"`
		RateLimits []struct {
			Window  string  `json:"window"`
			Limit   float64 `json:"limit"`
			Used    float64 `json:"used"`
			ResetAt *string `json:"reset_at"`
		} `json:"rate_limits"`
		Subscription *struct {
			DailyUsage        float64  `json:"daily_usage_usd"`
			WeeklyUsage       float64  `json:"weekly_usage_usd"`
			MonthlyUsage      float64  `json:"monthly_usage_usd"`
			DailyLimit        *float64 `json:"daily_limit_usd"`
			WeeklyLimit       *float64 `json:"weekly_limit_usd"`
			MonthlyLimit      *float64 `json:"monthly_limit_usd"`
			WeeklyWindowStart *string  `json:"weekly_window_start"`
		} `json:"subscription"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if a.Mode == "" && a.IsValid == nil {
		return fmt.Errorf("not a sub2api usage answer: %s", snippet(data))
	}
	unit := a.Unit
	if unit == "" {
		unit = "USD"
	}
	q.Currency = unit
	if a.IsValid != nil && !*a.IsValid || a.Status == "quota_exhausted" {
		q.Available = new(false)
	}
	if a.Quota != nil && a.Quota.Limit > 0 {
		q.Windows = append(q.Windows, upstream.QuotaWindow{Name: "total", Used: a.Quota.Used, Limit: a.Quota.Limit, Unit: unit})
	}
	for _, r := range a.RateLimits {
		w := upstream.QuotaWindow{Name: r.Window, Used: r.Used, Limit: r.Limit, Unit: unit, Span: int64(upstream.SpanOf(r.Window) / time.Second)}
		if r.ResetAt != nil {
			if t, ok := instant(*r.ResetAt); ok {
				w.ResetsAt = &t
			}
		}
		q.Windows = append(q.Windows, w)
	}
	if s := a.Subscription; s != nil {
		add := func(name string, used float64, limit *float64, reset *time.Time) {
			if limit != nil && *limit > 0 {
				q.Windows = append(q.Windows, upstream.QuotaWindow{Name: name, Used: used, Limit: *limit, Unit: unit,
					ResetsAt: reset, Span: int64(upstream.SpanOf(name) / time.Second)})
			}
		}
		var weekly *time.Time
		if s.WeeklyWindowStart != nil {
			if t, ok := instant(*s.WeeklyWindowStart); ok {
				weekly = new(t.Add(7 * 24 * time.Hour))
			}
		}
		add("day", s.DailyUsage, s.DailyLimit, nil)
		add("week", s.WeeklyUsage, s.WeeklyLimit, weekly)
		add("month", s.MonthlyUsage, s.MonthlyLimit, nil)
	}
	if a.Balance != nil {
		q.Balance = a.Balance
	}
	return nil
}

// generic reads the windows and balance a source's paths locate.
func generic(data []byte, src upstream.QuotaSource, q *upstream.Quota) error {
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	for _, p := range src.Windows {
		limit, ok := number(Lookup(doc, p.Limit))
		if !ok {
			return fmt.Errorf("window %s: no number at %s", p.Name, p.Limit)
		}
		w := upstream.QuotaWindow{Name: p.Name, Limit: limit, Unit: p.Unit, Span: int64(upstream.SpanOf(p.Name) / time.Second)}
		if p.Used != "" {
			if w.Used, ok = number(Lookup(doc, p.Used)); !ok {
				return fmt.Errorf("window %s: no number at %s", p.Name, p.Used)
			}
		} else {
			left, ok := number(Lookup(doc, p.Remaining))
			if !ok {
				return fmt.Errorf("window %s: no number at %s", p.Name, p.Remaining)
			}
			w.Used = max(limit-left, 0)
		}
		if p.Reset != "" {
			if t, ok := instant(Lookup(doc, p.Reset)); ok {
				w.ResetsAt = &t
			}
		}
		q.Windows = append(q.Windows, w)
	}
	if src.Balance != "" {
		f, ok := number(Lookup(doc, src.Balance))
		if !ok {
			return fmt.Errorf("no number at %s", src.Balance)
		}
		q.Balance = &f
	}
	return nil
}

// Lookup follows a path into a decoded JSON document: members and array
// indexes joined by dots, and [name=value] to take the element of an
// array whose member name is value. It returns nil when the path leads
// nowhere.
func Lookup(doc any, path string) any {
	v := doc
	for path != "" {
		var seg string
		switch i := strings.IndexAny(path, ".["); {
		case i < 0:
			seg, path = path, ""
		case path[i] == '.':
			seg, path = path[:i], path[i+1:]
		case i > 0:
			seg, path = path[:i], path[i:]
		default: // [name=value]
			end := strings.IndexByte(path, ']')
			if end < 0 {
				return nil
			}
			name, value, _ := strings.Cut(path[1:end], "=")
			path = strings.TrimPrefix(path[end+1:], ".")
			list, _ := v.([]any)
			v = nil
			for _, e := range list {
				if m, ok := e.(map[string]any); ok && fmt.Sprint(m[name]) == value {
					v = e
					break
				}
			}
			if v == nil {
				return nil
			}
			continue
		}
		switch x := v.(type) {
		case map[string]any:
			v = x[seg]
		case []any:
			n, err := strconv.Atoi(seg)
			if err != nil || n < 0 || n >= len(x) {
				return nil
			}
			v = x[n]
		default:
			return nil
		}
		if v == nil {
			return nil
		}
	}
	return v
}

// Reader reads the quotas of the providers that have a quota source, for
// the gateway's runtime.
type Reader struct{}

// Source returns p's quota source and the URL to read it from; see
// [Source].
func (Reader) Source(p *upstream.Provider, eps map[string]upstream.Endpoint) (upstream.QuotaSource, string, bool) {
	return Source(p, eps)
}

// Read reads one credential's quota; see [Read].
func (Reader) Read(ctx context.Context, client *http.Client, src upstream.QuotaSource, u, secret string, now time.Time) (upstream.Quota, error) {
	return Read(ctx, client, src, u, secret, now)
}
