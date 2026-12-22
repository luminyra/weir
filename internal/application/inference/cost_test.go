package inference

import (
	"math"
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
	if got := Estimate(price, true, 1000, 100, 0); got != 4_500_000 {
		t.Errorf("estimate %v", got)
	}
	if got := Estimate(price, false, 1000, 100, 0); got != 0 {
		t.Errorf("estimate without price %v", got)
	}
	// A limit no budget can cover reserves all it can, rather than nothing.
	if got := Estimate(price, true, 1000, math.MaxInt64, 0); got != math.MaxInt64 {
		t.Errorf("huge estimate %v", got)
	}
	m := Meter(u)
	if m[toll.Requests] != 1 || m[toll.ReasoningTokens] != 50 {
		t.Errorf("meter %v", m)
	}

	// Web searches are priced at web_search_calls; a price without that
	// rate leaves them unpriced.
	search := toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 3 * toll.DollarPerMillion, toll.WebSearchCalls: 10_000 * toll.DollarPerMillion}}
	if cost, unpriced := Cost(search, true, usage.Tokens{Input: 1000, WebSearches: 2}); cost != 23_000_000 || unpriced {
		t.Errorf("searches %v %v", cost, unpriced)
	}
	if _, unpriced := Cost(price, true, usage.Tokens{Input: 1000, WebSearches: 1}); !unpriced {
		t.Error("searches without a rate are priced")
	}
	if got := Estimate(search, true, 1000, 0, 3); got != 33_000_000 {
		t.Errorf("estimate with searches %v", got)
	}
}

func TestCharge(t *testing.T) {
	price := toll.Price{Rates: map[toll.Meter]toll.Rate{toll.AudioSeconds: toll.PerMinute(6 * toll.Milli)}}
	if cost, unpriced := Charge(price, true, toll.Usage{toll.Requests: 1, toll.AudioSeconds: 60}); cost != 6*toll.Milli || unpriced {
		t.Errorf("seconds %v %v", cost, unpriced)
	}
	if cost, unpriced := Charge(price, true, toll.Usage{toll.InputCharacters: 5}); cost != 0 || !unpriced {
		t.Errorf("characters %v %v", cost, unpriced)
	}
	if _, unpriced := Charge(toll.Price{}, false, toll.Usage{toll.Requests: 1}); unpriced {
		t.Error("a request alone is not unpriced")
	}
	if _, unpriced := Charge(toll.Price{}, false, toll.Usage{toll.Requests: 1, toll.AudioSeconds: 3}); !unpriced {
		t.Error("no price")
	}
	if got := EstimateUsage(price, true, toll.Usage{toll.AudioSeconds: 120}); got != 12*toll.Milli {
		t.Errorf("estimate %v", got)
	}
	if got := EstimateUsage(toll.Price{Rates: map[toll.Meter]toll.Rate{"x": -1}}, true, toll.Usage{"x": 1}); got != 0 {
		t.Errorf("bad price estimate %v", got)
	}
}
