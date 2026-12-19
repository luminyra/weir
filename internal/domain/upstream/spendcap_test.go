package upstream

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/toll"
)

func TestParsePriceRate(t *testing.T) {
	good := map[string]toll.Factor{"": toll.One, "1": toll.One, "0.5": toll.One / 2, "1.2": 1_200_000, "0.001": 1000, "1000": 1000 * toll.One, "2.125": 2_125_000}
	for s, want := range good {
		if got, err := ParsePriceRate(s); err != nil || got != want {
			t.Errorf("%q: %v %v, want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"0", "0.000", "-1", "1000.001", "1001", "0.0005", "1e2", "abc", " 1", ".5", "1."} {
		if _, err := ParsePriceRate(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	for in, want := range map[string]string{"0.500": "0.5", "1": "", "1.000": "", " 2 ": "2", "": ""} {
		if got, err := NormalizePriceRate(in); err != nil || got != want {
			t.Errorf("normalize %q: %q %v, want %q", in, got, err, want)
		}
	}
}

func TestScale(t *testing.T) {
	cases := []struct {
		a    toll.Amount
		f    toll.Factor
		want toll.Amount
	}{
		{1_000_000_000, toll.One / 2, 500_000_000},
		{3, toll.One / 2, 2}, // 1.5 rounds half away from zero
		{-3, toll.One / 2, -2},
		{1, 1000, 0},
		{999, 1_200_000, 1199},             // 1198.8
		{123_456_789, 333_000, 41_111_111}, // 41111110.737
		{0, 5 * toll.One, 0},
		{7, toll.One, 7},
		{math.MaxInt64, 2 * toll.One, math.MaxInt64},
		{toll.Amount(math.MaxInt64 / 500), 1000 * toll.One, math.MaxInt64},
		{-toll.Amount(math.MaxInt64 / 500), 1000 * toll.One, -math.MaxInt64},
	}
	for _, c := range cases {
		if got := Scale(c.a, c.f); got != c.want {
			t.Errorf("Scale(%d, %v) = %d, want %d", c.a, c.f, got, c.want)
		}
	}
	// An exact multiple stays exact, however large.
	if got := Scale(9_000_000_000_000, 1_500_000); got != 13_500_000_000_000 {
		t.Errorf("large %d", got)
	}
	c := Credential{PriceRate: "0.25"}
	if c.Rate() != 250_000 || (*Credential)(nil).Rate() != toll.One || (&Credential{PriceRate: "bad"}).Rate() != toll.One {
		t.Error("Rate")
	}
}

func TestSpendCapValidate(t *testing.T) {
	c := SpendCap{Amount: " 25.5 ", Window: "week"}
	if err := c.Validate(); err != nil || c.Amount != "25.50" || c.Max() != 25_500_000_000 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, w := range []string{"day", "month", "5h", "24h", "12s"} {
		if err := (&SpendCap{Amount: "1", Window: w}).Validate(); err != nil {
			t.Errorf("%s: %v", w, err)
		}
	}
	bad := []SpendCap{{Amount: "0", Window: "day"}, {Amount: "-1", Window: "day"}, {Amount: "x", Window: "day"},
		{Amount: "", Window: "day"}, {Amount: "1", Window: "year"}, {Amount: "1", Window: "1s"}, {Amount: "1"}}
	for _, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("%+v accepted", b)
		}
	}
	cred := Credential{Label: "a", Secret: "s", PriceRate: "1.500", SpendCap: &SpendCap{Amount: "3", Window: "day"}}
	if err := cred.Validate(); err != nil || cred.PriceRate != "1.5" || cred.SpendCap.Amount != "3.00" {
		t.Errorf("credential %+v %v", cred, err)
	}
	cred.PriceRate = "0"
	if err := cred.Validate(); err == nil || !strings.Contains(err.Error(), "price_rate") {
		t.Errorf("zero rate %v", err)
	}
}

func TestSpendCapSpan(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 19, 15, 30, 0, 0, loc) // a Saturday
	day, _ := SpendCap{Amount: "1", Window: "day"}.Span(now, loc)
	if !day.From.Equal(time.Date(2026, 12, 19, 0, 0, 0, 0, loc)) || day.N != 1 || !day.End().Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, loc)) {
		t.Errorf("day %+v", day)
	}
	week, _ := SpendCap{Amount: "1", Window: "week"}.Span(now, loc)
	if !week.From.Equal(time.Date(2026, 12, 14, 0, 0, 0, 0, loc)) || !week.End().Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, loc)) {
		t.Errorf("week %+v", week)
	}
	month, _ := SpendCap{Amount: "1", Window: "month"}.Span(now, loc)
	if !month.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, loc)) || !month.End().Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, loc)) {
		t.Errorf("month %+v", month)
	}
	roll, _ := SpendCap{Amount: "1", Window: "6h"}.Span(now, loc)
	if !roll.Rolling || roll.N != 12 || roll.Bucket != 30*time.Minute || !roll.End().Equal(now.Add(30*time.Minute)) {
		t.Errorf("rolling %+v", roll)
	}
	if _, ok := (SpendCap{Window: "year"}).Span(now, loc); ok {
		t.Error("bad window spans")
	}
}

func TestSpendCapSettle(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cal := CapSpan{From: from, Bucket: 31 * 24 * time.Hour, N: 1}
	if spent, until := cal.Settle([]toll.Amount{4 * toll.Dollar}, 5*toll.Dollar); spent != 4*toll.Dollar || !until.IsZero() {
		t.Errorf("under %v %v", spent, until)
	}
	if _, until := cal.Settle([]toll.Amount{5 * toll.Dollar}, 5*toll.Dollar); !until.Equal(cal.End()) {
		t.Errorf("at the cap until %v", until)
	}
	// A rolling window frees its oldest buckets one by one.
	roll := CapSpan{From: from, Bucket: time.Hour, N: 12, Rolling: true}
	b := make([]toll.Amount, 12)
	b[0], b[3], b[11] = 2*toll.Dollar, 3*toll.Dollar, toll.Dollar
	spent, until := roll.Settle(b, 5*toll.Dollar)
	// 6 spent; once bucket 0 leaves (at from+12h) 4 is under 5.
	if spent != 6*toll.Dollar || !until.Equal(from.Add(12*time.Hour)) {
		t.Errorf("rolling %v %v", spent, until)
	}
	_, until = roll.Settle(b, 3*toll.Dollar)
	// 4 after bucket 0 leaves, 1 after bucket 3 leaves at from+15h.
	if !until.Equal(from.Add(15 * time.Hour)) {
		t.Errorf("rolling deeper %v", until)
	}
	if _, until := roll.Settle(b, 0); !until.IsZero() {
		t.Error("no cap holds")
	}
}

func TestModels(t *testing.T) {
	if got := NormalizeModels([]string{" a", "b ", "a", "", "  ", "c"}); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("normalize %v", got)
	}
	if NormalizeModels(nil) != nil || NormalizeModels([]string{}) == nil {
		t.Error("nil and empty")
	}
	p := Provider{Name: "p", Models: []string{"a"}}
	if err := p.Validate(); err != nil {
		t.Error(err)
	}
	p.Models = []string{strings.Repeat("x", 257)}
	if err := p.Validate(); err == nil {
		t.Error("long name accepted")
	}
	p.Models = make([]string, MaxModels+1)
	for i := range p.Models {
		p.Models[i] = "m"
	}
	if err := p.Validate(); err == nil {
		t.Error("too many accepted")
	}
	p.Models = []string{"a\nb"}
	if err := p.Validate(); err == nil {
		t.Error("control character accepted")
	}
}
