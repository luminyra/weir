package upstream

import (
	"strings"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
)

// The currencies of a credential's balance: weir prices requests in
// dollars and converts them to yuan at pricing.cny_per_usd.
const (
	CurrencyUSD = "USD"
	CurrencyCNY = "CNY"
)

// Balance is what an admin says a credential's account had left at a
// moment, for a vendor whose balance weir cannot read, such as an
// OpenAI or Anthropic API key or a prepaid relay: from then on weir
// subtracts what the credential spent, as the usage log prices it, and
// shows the rest as the credential's quota balance, marked estimated.
// Setting it again, such as after a top-up, starts again from the new
// amount.
type Balance struct {
	// Amount is the balance at Since, a decimal string such as "120.5";
	// it may be zero.
	Amount string `json:"amount"`
	// Currency is CurrencyUSD, the default, or CurrencyCNY.
	Currency string `json:"currency,omitempty"`
	// Low is the estimated balance under which weir sends
	// provider.balance_low, a decimal string; empty sends none.
	Low string `json:"low,omitempty"`
	// Since is when the amount was set; weir sets it whenever the amount
	// or the currency changes. A change that names a later time than the
	// one kept starts again as well, from the moment of the change.
	Since time.Time `json:"since"`
}

// Validate checks the balance and puts its amounts in canonical form.
func (b *Balance) Validate() error {
	a, err := toll.ParseAmount(strings.TrimSpace(b.Amount))
	if err != nil || a < 0 {
		return domain.Invalid("balance.amount", `must be a number not below 0, such as "120.5"`)
	}
	b.Amount = a.String()
	switch strings.ToUpper(b.Currency) {
	case "", CurrencyUSD:
		b.Currency = CurrencyUSD
	case CurrencyCNY:
		b.Currency = CurrencyCNY
	default:
		return domain.Invalid("balance.currency", `must be "USD" or "CNY"`)
	}
	if strings.TrimSpace(b.Low) != "" {
		l, err := toll.ParseAmount(strings.TrimSpace(b.Low))
		if err != nil || l < 0 {
			return domain.Invalid("balance.low", `must be a number not below 0, such as "10"`)
		}
		b.Low = l.String()
	} else {
		b.Low = ""
	}
	return nil
}

// Stamp sets Since to now when b is new, when its amount or currency
// differ from prev's or when it asks for a later start than prev's, as
// after a top-up to the same amount. It keeps prev's otherwise, so that
// changing only the low mark does not restart the count.
func (b *Balance) Stamp(prev *Balance, now time.Time) {
	if prev != nil && !prev.Since.IsZero() && prev.Amount == b.Amount && prev.Currency == b.Currency && !b.Since.After(prev.Since) {
		b.Since = prev.Since
		return
	}
	b.Since = now.UTC()
}

// Left is what is left of the balance after spent dollars, at cnyPerUSD
// yuan a dollar for a balance in yuan, as a float for the quota.
func (b Balance) Left(spent toll.Amount, cnyPerUSD float64) float64 {
	start, _ := toll.ParseAmount(strings.TrimSpace(b.Amount))
	used := float64(spent) / float64(toll.Dollar)
	if b.Currency == CurrencyCNY {
		used *= cnyPerUSD
	}
	return float64(start)/float64(toll.Dollar) - used
}

// LowMark is the low mark as a float, and whether there is one.
func (b Balance) LowMark() (float64, bool) {
	if b.Low == "" {
		return 0, false
	}
	l, err := toll.ParseAmount(b.Low)
	if err != nil {
		return 0, false
	}
	return float64(l) / float64(toll.Dollar), true
}
