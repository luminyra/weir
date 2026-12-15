package inference

import (
	"testing"
	"time"

	"github.com/luminyra/resil"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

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
	cands := []Candidate{{Up: up, Target: routing.Target{Model: "a"}}, {Up: up, Target: routing.Target{Model: "b"}}}
	group := func(i int) []Candidate { return cands[i : i+1] }
	if got := h.byQuota(2, group, func(i int) int { return []int{1, 3}[i] }, time.Now(), func(n int) int { return n - 1 }); got != 1 {
		t.Errorf("tie by weight: %d", got)
	}
}
