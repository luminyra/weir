package inference

import (
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/resil"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestProxyDownSkips(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	proxy := uuid.NewV7()
	behind := upstream.Provider{Name: "behind", ProxyID: &proxy, ProxyDown: true,
		Credentials: []upstream.Credential{{ID: uuid.NewV7(), Label: "k"}}}
	direct := upstream.Provider{Name: "direct", Credentials: []upstream.Credential{{ID: uuid.NewV7(), Label: "k"}}}
	st := &State{upstreams: map[string]*Upstream{
		"behind": {Provider: behind, Pool: behind.Credentials},
		"direct": {Provider: direct, Pool: direct.Credentials},
	}}
	r, err := NewRouter(st, RouterOptions{Now: func() time.Time { return now }, Outlier: resil.OutlierConfig[string]{}})
	if err != nil {
		t.Fatal(err)
	}
	first := Credentials(st.upstreams["behind"], routing.Target{Provider: "behind", Model: "m", Priority: 2}, upstream.Endpoint{})
	second := Credentials(st.upstreams["direct"], routing.Target{Provider: "direct", Model: "m", Priority: 1}, upstream.Endpoint{})
	ok, until, rl, reason := r.Health().availability(first[0])
	if ok || reason != "proxy_down" || rl || !until.IsZero() {
		t.Fatalf("behind a down proxy: %v %v %v %q", ok, until, rl, reason)
	}
	var skipped []string
	got, ok, _ := r.Health().Pick(append(first, second...), routing.StrategyPriority, map[string]bool{}, "", "", func(int) int { return 0 }, nil,
		func(c Candidate, why string) { skipped = append(skipped, c.Up.Name+":"+why) })
	if !ok || got.Up.Name != "direct" || len(skipped) != 1 || skipped[0] != "behind:proxy_down" {
		t.Fatalf("pick %v %v %v", got.Up.Name, ok, skipped)
	}
	// Only the other target left: none is usable, and not for a rate limit.
	if _, ok, why := r.Health().Pick(first, routing.StrategyPriority, map[string]bool{}, "", "", func(int) int { return 0 }, nil, nil); ok || why.RateLimit {
		t.Fatalf("picked behind a down proxy, or waits as for a rate limit: %+v", why)
	}
	// Back up: the next snapshot takes it at once.
	behind.ProxyDown = false
	st.upstreams["behind"].Provider = behind
	up := Credentials(st.upstreams["behind"], routing.Target{Provider: "behind", Model: "m"}, upstream.Endpoint{})
	if ok, _, _ := r.Health().Available(up[0]); !ok {
		t.Fatal("still out after the proxy came back")
	}
}
