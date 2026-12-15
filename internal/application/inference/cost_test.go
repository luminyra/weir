package inference

import (
	"testing"

	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/domain/usage"
)

func TestCostAndEstimate(t *testing.T) {
	price := toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 3 * toll.DollarPerMillion, toll.OutputTokens: 15 * toll.DollarPerMillion}}
	u := usage.Tokens{Input: 1000, Output: 100, Reasoning: 50}
	cost, unpriced := Cost(price, true, u)
	if cost != 4_500_000 || unpriced {
		t.Errorf("cost %v %v", cost, unpriced)
	}
	cost, unpriced = Cost(price, true, usage.Tokens{Input: 1, CacheRead: 10})
	if !unpriced {
		t.Errorf("cache reads without a rate: %v %v", cost, unpriced)
	}
	if cost, unpriced := Cost(toll.Price{}, false, u); cost != 0 || !unpriced {
		t.Errorf("no price: %v %v", cost, unpriced)
	}
	if cost, unpriced := Cost(toll.Price{}, false, usage.Tokens{}); cost != 0 || unpriced {
		t.Errorf("no usage: %v %v", cost, unpriced)
	}
	if got := Estimate(price, true, 1000, 100); got != 4_500_000 {
		t.Errorf("estimate %v", got)
	}
	if got := Estimate(price, false, 1000, 100); got != 0 {
		t.Errorf("estimate without price %v", got)
	}
	m := Meter(u)
	if m[toll.Requests] != 1 || m[toll.ReasoningTokens] != 50 {
		t.Errorf("meter %v", m)
	}
}
