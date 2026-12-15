package inference

import (
	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/domain/usage"
)

// Meter converts token counts into toll's meters.
func Meter(u usage.Tokens) toll.Usage {
	return toll.Usage{
		toll.InputTokens:        u.Input,
		toll.CacheReadTokens:    u.CacheRead,
		toll.CacheWrite5mTokens: u.CacheWrite5m,
		toll.CacheWrite1hTokens: u.CacheWrite1h,
		toll.OutputTokens:       u.Output,
		toll.ReasoningTokens:    u.Reasoning,
		toll.Requests:           1,
	}
}

// Cost charges usage at a price. unpriced reports usage that the price
// does not cover, such as a model with no price at all.
func Cost(price toll.Price, found bool, u usage.Tokens) (cost toll.Amount, unpriced bool) {
	if !found {
		return 0, !u.IsZero()
	}
	b, err := price.Charge(Meter(u), "")
	if err != nil {
		return 0, true
	}
	for _, m := range b.Unpriced {
		if m != toll.Requests && m != toll.ReasoningTokens {
			unpriced = true
		}
	}
	return b.Total, unpriced
}

// Estimate is what a request may cost at most, for a budget reservation:
// its estimated input tokens at the input rate, and its output limit at
// the output rate.
func Estimate(price toll.Price, found bool, inputTokens, maxTokens int) toll.Amount {
	if !found {
		return 0
	}
	b, err := price.Charge(Meter(usage.Tokens{Input: int64(inputTokens), Output: int64(maxTokens)}), "")
	if err != nil {
		return 0
	}
	return b.Total
}
