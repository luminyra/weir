package weir

import (
	"testing"
	"time"

	"github.com/luminyra/toll/budget"
)

func TestPeriod(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC) // Jan 1 in Shanghai
	five := budget.Rolling(5 * time.Hour)
	for _, tc := range []struct {
		w    budget.Window
		loc  *time.Location
		want string
	}{
		{budget.Day, nil, "2026-12-31"},
		{budget.Day, shanghai, "2027-01-01"},
		{budget.Week, time.UTC, "2026-W53"},
		{budget.Month, shanghai, "2027-01"},
		{five, time.UTC, now.Truncate(5 * time.Hour).Format(time.RFC3339)},
	} {
		if got := period(tc.w, now, tc.loc); got != tc.want {
			t.Errorf("period(%s, %v) = %q, want %q", tc.w, tc.loc, got, tc.want)
		}
	}
	if period(budget.Window{}, now, nil) != "" {
		t.Error("invalid window has a period")
	}
}

func TestDue(t *testing.T) {
	a := &app{}
	now := time.Now()
	if !a.due("s", now) || a.due("s", now.Add(time.Second)) || !a.due("s", now.Add(spendCheckInterval)) {
		t.Error("checks not spaced")
	}
}
