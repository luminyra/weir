package gateway

import (
	"time"

	"github.com/luminyra/weir/internal/provider"
)

// TargetStatus is what one instance knows of a route's target with one of
// its provider's credentials: whether it takes requests now, and how fast
// it answered lately.
type TargetStatus struct {
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Credential string `json:"credential,omitzero"`
	Priority   int    `json:"priority,omitzero"`
	Weight     int    `json:"weight,omitzero"`
	// Available is true when the target and credential may take a
	// request now.
	Available bool `json:"available"`
	// CoolingUntil is when a cooldown ends; RateLimited says it is one
	// for a rate limit.
	CoolingUntil *time.Time `json:"cooling_until,omitzero"`
	RateLimited  bool       `json:"rate_limited,omitzero"`
	// TTFTMillis and TokensPerSecond are this instance's moving averages
	// of the time to the first token and the output speed, over Samples
	// requests, the last at MeasuredAt; absent before the first.
	TTFTMillis      *int64     `json:"ttft_ms,omitzero"`
	TokensPerSecond float64    `json:"tokens_per_second,omitzero"`
	Samples         int        `json:"samples,omitzero"`
	MeasuredAt      *time.Time `json:"measured_at,omitzero"`
}

// RouteStatus returns the status of each target and credential of a
// route, by name, as this instance sees it.
func (g *Gateway) RouteStatus(name string) ([]TargetStatus, bool) {
	st := g.State()
	rt, ok := st.Route(name, true)
	if !ok {
		return nil, false
	}
	out := []TargetStatus{}
	for _, t := range rt.Targets {
		up, ok := st.Upstream(t.Provider)
		if !ok {
			continue
		}
		for _, c := range credentials(up, t, provider.Endpoint{}) {
			out = append(out, g.targetStatus(c))
		}
	}
	return out, true
}

func (g *Gateway) targetStatus(c candidate) TargetStatus {
	s := TargetStatus{Provider: c.up.Name, Model: c.target.Model, Credential: c.label(), Priority: c.target.Priority, Weight: c.target.Weight}
	ok, until, rl := g.health.available(c)
	s.Available = ok
	if !until.IsZero() {
		s.CoolingUntil, s.RateLimited = &until, rl
	}
	if sp, ok := g.health.speeds.get(c.id()); ok {
		ms := int64(sp.TTFT * 1000)
		at := sp.At
		s.TTFTMillis, s.TokensPerSecond, s.Samples, s.MeasuredAt = &ms, sp.TPS, sp.Samples, &at
	}
	return s
}
