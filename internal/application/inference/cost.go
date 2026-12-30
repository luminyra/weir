package inference

import (
	"errors"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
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
		toll.WebSearchCalls:     u.WebSearches,
		toll.Requests:           1,
	}
}

// Cost charges usage at a price, for the service tier that served it, as
// the provider names it. unpriced reports usage that the price does not
// cover, such as a model with no price at all, or a tier it does not list,
// which is charged as the standard one.
func Cost(price toll.Price, found bool, u usage.Tokens, tier string) (cost toll.Amount, unpriced bool) {
	if !found {
		return 0, !u.IsZero()
	}
	cost, unpriced = charge(price, true, Meter(u), tier)
	return cost, unpriced || !u.IsZero() && !TierPriced(price, tier)
}

// PriceTier is the service tier of a price that a request or an answer names,
// empty for the standard price, which providers call by several names. The
// tiers that cost less, or were paid for in advance, are the standard one
// where a price does not list them.
func PriceTier(price toll.Price, name string) string {
	name = strings.ToLower(name)
	name = strings.TrimPrefix(name, "service_tier_") // Gemini's enum
	if _, ok := price.ServiceTiers[name]; ok {
		return name
	}
	if _, ok := price.ServiceTiers["priority"]; ok && name == "fast" {
		return "priority" // OpenAI's newer name of it
	}
	switch name {
	case "auto", "default", "standard", "standard_only", "on_demand", "unspecified", "flex", "batch", "scale":
		return ""
	}
	return name
}

// TierPriced reports whether a price covers a service tier.
func TierPriced(price toll.Price, name string) bool {
	tier := PriceTier(price, name)
	_, ok := price.ServiceTiers[tier]
	return ok || tier == ""
}

// Charge charges metered usage at a price, as [Cost] does: unpriced
// reports a quantity of a meter the price has no rate for, apart from
// requests and reasoning tokens, which only describe a call.
func Charge(price toll.Price, found bool, u toll.Usage) (cost toll.Amount, unpriced bool) {
	return charge(price, found, u, "")
}

func charge(price toll.Price, found bool, u toll.Usage, tier string) (cost toll.Amount, unpriced bool) {
	if !found {
		for m, q := range u {
			if q > 0 && m != toll.Requests {
				return 0, true
			}
		}
		return 0, false
	}
	tier = PriceTier(price, tier)
	b, err := price.Charge(atTier(price, u, tier), tier)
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

// atTier is the usage to charge in a service tier. A tier dearer than the
// model's reasoning rate that lists none of its own charges reasoning as other
// output, not at the standard rate.
func atTier(price toll.Price, u toll.Usage, tier string) toll.Usage {
	st := price.ServiceTiers[tier]
	if _, own := st.Rates[toll.ReasoningTokens]; own || st.Rates[toll.OutputTokens] <= price.Rates[toll.ReasoningTokens] {
		return u
	}
	u = maps.Clone(u)
	delete(u, toll.ReasoningTokens)
	return u
}

// Estimate is what usage that a request may reach costs in a service tier,
// for a budget reservation: its estimated input tokens, its output limit and
// the web searches it may run. The provider may serve it at the standard
// price instead, if that is more.
func Estimate(price toll.Price, found bool, u usage.Tokens, tier string) toll.Amount {
	return max(estimate(price, found, Meter(u), tier), estimate(price, found, Meter(u), ""))
}

// EstimateUsage is what usage that a request may reach costs, for a
// budget reservation. A cost that no Amount can hold is the largest one,
// which every budget refuses.
func EstimateUsage(price toll.Price, found bool, u toll.Usage) toll.Amount {
	return estimate(price, found, u, "")
}

func estimate(price toll.Price, found bool, u toll.Usage, tier string) toll.Amount {
	if !found {
		return 0
	}
	tier = PriceTier(price, tier)
	b, err := price.Charge(atTier(price, u, tier), tier)
	if errors.Is(err, toll.ErrOverflow) {
		return math.MaxInt64
	}
	if err != nil {
		return 0
	}
	return b.Total
}

// Rated is a cost at a credential's price rate: what a request served by
// cred costs, the model's price times the rate, rounded to a nano-dollar.
// A nil credential, or one without a rate, leaves the cost unchanged.
func Rated(cost toll.Amount, cred *upstream.Credential) toll.Amount {
	return upstream.Scale(cost, cred.Rate())
}

// The meters of image tokens, which toll does not predefine. OpenAI prices
// them apart from text tokens.
const (
	ImageInputTokens  toll.Meter = "image_input_tokens"
	ImageOutputTokens toll.Meter = "image_output_tokens"
)

// Ways are the ways providers bill a kind of request: each the meters that
// together price it in full.
type Ways [][]toll.Meter

// WaysOf returns the ways providers bill the requests of a route's kind.
func WaysOf(kind string) Ways {
	switch kind {
	case routing.KindEmbedding, routing.KindRerank:
		return Ways{{toll.InputTokens}}
	case routing.KindTranscription:
		return Ways{{toll.AudioSeconds}, {toll.InputTokens, toll.AudioInputTokens, toll.OutputTokens}}
	case routing.KindSpeech:
		return Ways{{toll.InputCharacters}, {toll.Seconds}, {toll.InputTokens, toll.AudioOutputTokens}}
	case routing.KindImage:
		return Ways{{toll.OutputImages}, {toll.InputTokens, ImageOutputTokens}}
	}
	return Ways{{toll.InputTokens, toll.OutputTokens}}
}

// What an application that charges for its usage is refused with a target,
// for want of a price: everything, or the requests of [NarrowWays].
const (
	RefusedAll       = "all"
	RefusedSearch    = "web_search"
	RefusedPlainText = "plain_text"
	RefusedPlain     = "plain_audio"
	RefusedEdits     = "image_edit"
)

// NarrowWays returns the ways providers bill those requests of a route's
// kind that fewer prices cover, and what they are: chats that search the
// web, transcripts in plain text and bare audio, which have no room for a
// count of tokens, and edits of images. There are none of other kinds.
func NarrowWays(kind string) (name string, ways Ways) {
	switch kind {
	case routing.KindEmbedding, routing.KindRerank:
		return "", nil
	case routing.KindTranscription:
		return RefusedPlainText, Ways{{toll.AudioSeconds}}
	case routing.KindSpeech:
		return RefusedPlain, Ways{{toll.InputCharacters}, {toll.Seconds}}
	case routing.KindImage:
		return RefusedEdits, Ways{{toll.OutputImages}, {toll.InputTokens, ImageInputTokens, ImageOutputTokens}, {toll.InputTokens, toll.Images, ImageOutputTokens}}
	}
	return RefusedSearch, Ways{{toll.InputTokens, toll.OutputTokens, toll.WebSearchCalls}}
}

// Covered reports whether a price has a rate for all the meters of one of
// the ways.
func (w Ways) Covered(price toll.Price, found bool) bool {
	return slices.ContainsFunc(w, func(meters []toll.Meter) bool {
		u := toll.Usage{}
		for _, m := range meters {
			u[m] = 1
		}
		_, unpriced := Charge(price, found, u)
		return !unpriced
	})
}

func (w Ways) String() string {
	var ways []string
	for _, meters := range w {
		var names []string
		for _, m := range meters {
			names = append(names, string(m))
		}
		ways = append(ways, strings.Join(names, " and "))
	}
	return strings.Join(ways, ", or ")
}
