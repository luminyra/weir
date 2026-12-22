package inference

import (
	"github.com/luminyra/resil"
	"github.com/luminyra/weir/internal/domain/routing"
	"testing"
	"time"
)

func TestEjectedRouteAdvertisesRecoveryTime(t *testing.T) {
	now := time.Now()
	called := false
	h, err := newHealth(resil.OutlierConfig[string]{ConsecutiveFailures: 1, BaseEjection: 10 * time.Second, OnEject: func(string, time.Duration) { called = true }}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	c := Candidate{Up: &Upstream{Name: "single"}, Target: routing.Target{Model: "strict", Weight: 1}}
	h.Failure(c)
	_, ok, why := h.Pick([]Candidate{c}, "", nil, "", "", nil, nil, nil)
	if ok || why.RateLimit || !called || why.RetryAt.Sub(now) != 10*time.Second {
		t.Fatalf("retry hint %+v", why)
	}
}
