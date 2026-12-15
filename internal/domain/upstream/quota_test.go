package upstream

import (
	"strings"
	"testing"
	"time"
)

func TestQuotaSourceValidate(t *testing.T) {
	good := []QuotaSource{
		{Kind: QuotaDeepSeek},
		{Kind: QuotaOff},
		{Kind: QuotaSub2API, URL: "https://relay/v1/usage", Interval: "5m", LowBalance: 5},
		{Kind: QuotaJSON, URL: "https://x", Auth: "none", Balance: "a.b"},
		{Kind: QuotaJSON, URL: "https://x", Windows: []QuotaPaths{{Name: "5h", Remaining: "r", Limit: "l"}}},
	}
	for _, q := range good {
		if err := q.Validate(); err != nil {
			t.Errorf("%+v: %v", q, err)
		}
	}
	bad := []QuotaSource{
		{Kind: "magic"},
		{Kind: QuotaDeepSeek, URL: "ftp://x"},
		{Kind: QuotaDeepSeek, Auth: "basic"},
		{Kind: QuotaDeepSeek, Interval: "10s"},
		{Kind: QuotaDeepSeek, Interval: "soon"},
		{Kind: QuotaDeepSeek, LowBalance: -1},
		{Kind: QuotaDeepSeek, Balance: "a"},
		{Kind: QuotaJSON, Balance: "a"},
		{Kind: QuotaJSON, URL: "https://x"},
		{Kind: QuotaJSON, URL: "https://x", Windows: []QuotaPaths{{Name: "5h", Limit: "l"}}},
	}
	for _, q := range bad {
		if err := q.Validate(); err == nil {
			t.Errorf("%+v accepted", q)
		}
	}
	p := Provider{Name: "p", Quota: &QuotaSource{Kind: "magic"}}
	if err := p.Validate(); err == nil {
		t.Error("provider with a bad quota accepted")
	}
}

func TestQuotaRank(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	read := &now
	week := int64(7 * 24 * 3600)
	five := int64(5 * 3600)
	q := Quota{ReadAt: read, Windows: []QuotaWindow{
		{Name: "5h", Used: 10, Limit: 100, ResetsAt: at(2 * time.Hour), Span: five},
		{Name: "week", Used: 50, Limit: 100, ResetsAt: at(30*time.Hour + 20*time.Minute), Span: week},
	}}
	tier, renewal, share := q.Rank(now)
	if tier != 0 || !renewal.Equal(now.Add(30*time.Hour)) || share != 0.5 {
		t.Errorf("the week decides: %d %v %v", tier, renewal, share)
	}
	q.Windows[0].Used = 95
	if tier, _, share := q.Rank(now); tier != 2 || share != 0.95 {
		t.Errorf("high: %d %v", tier, share)
	}
	if tier, _, _ := (&Quota{ReadAt: read}).Rank(now); tier != 1 {
		t.Error("no windows")
	}
	if tier, _, _ := (&Quota{ReadAt: read, Error: "x"}).Rank(now); tier != 1 {
		t.Error("failed read")
	}
	if tier, _, _ := (&Quota{ReadAt: read, Windows: []QuotaWindow{{Name: "total", Used: 1, Limit: 10}}}).Rank(now); tier != 1 {
		t.Error("a window without renewal")
	}
	// Spans unknown: the later renewal decides.
	q2 := Quota{ReadAt: read, Windows: []QuotaWindow{
		{Name: "a", Used: 1, Limit: 10, ResetsAt: at(time.Hour)},
		{Name: "b", Used: 1, Limit: 10, ResetsAt: at(9 * time.Hour)},
	}}
	if _, renewal, _ := q2.Rank(now); !renewal.Equal(now.Add(9 * time.Hour)) {
		t.Errorf("later renewal: %v", renewal)
	}
}

func TestQuotaExhausted(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	q := Quota{ReadAt: &now, Windows: []QuotaWindow{
		{Name: "5h", Used: 100, Limit: 100, ResetsAt: at(time.Hour)},
		{Name: "week", Used: 100, Limit: 100, ResetsAt: at(48 * time.Hour)},
		{Name: "old", Used: 100, Limit: 100, ResetsAt: at(-time.Hour)},
	}}
	if spent, until := q.Exhausted(now); !spent || !until.Equal(now.Add(48*time.Hour)) {
		t.Errorf("%v %v", spent, until)
	}
	if spent, _ := q.Exhausted(now.Add(49 * time.Hour)); spent {
		t.Error("renewed windows still spent")
	}
	q.Error = "boom"
	if spent, _ := q.Exhausted(now); spent {
		t.Error("a failed read blocks")
	}
	zero := 0.0
	b := Quota{ReadAt: &now, Balance: &zero, Currency: "CNY"}
	if spent, until := b.Exhausted(now); !spent || !until.IsZero() {
		t.Error("zero balance")
	}
	if s := q.String() + b.String(); !strings.Contains(s, "5h 100% used, renews") || !strings.Contains(s, "balance 0 CNY") {
		t.Errorf("string %q", s)
	}
	for name, want := range map[string]time.Duration{"5h": 5 * time.Hour, "day": 24 * time.Hour, "weekly": 168 * time.Hour, "month": 720 * time.Hour, "x": 0} {
		if got := SpanOf(name); got != want {
			t.Errorf("SpanOf(%s) = %v", name, got)
		}
	}
	if (QuotaWindow{}).Share() != 0 {
		t.Error("share of nothing")
	}
}
