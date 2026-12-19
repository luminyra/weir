package upstream

import (
	"math"
	"math/bits"
	"regexp"
	"strings"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/spend"
)

// MaxPriceRate is the largest price rate of a credential.
const MaxPriceRate = 1000 * toll.One

// priceRateText is the form of a price rate: up to four whole digits and
// up to three decimals.
var priceRateText = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,3})?$`)

// ParsePriceRate parses a credential's price rate, a decimal multiplier
// of the model's price such as "0.5" or "1.2": above 0, at most 1000,
// with at most three decimals. Empty is 1.
func ParsePriceRate(s string) (toll.Factor, error) {
	if s == "" {
		return toll.One, nil
	}
	f, err := toll.ParseFactor(s)
	if !priceRateText.MatchString(s) || err != nil || f <= 0 || f > MaxPriceRate {
		return 0, domain.Invalid("price_rate", `must be a decimal number above 0 and at most 1000, with at most 3 decimals, such as "0.5"`)
	}
	return f, nil
}

// NormalizePriceRate returns a valid price rate in its shortest form:
// "0.500" is "0.5", and 1 is empty.
func NormalizePriceRate(s string) (string, error) {
	f, err := ParsePriceRate(strings.TrimSpace(s))
	if err != nil {
		return "", err
	}
	if f == toll.One {
		return "", nil
	}
	return f.String(), nil
}

// Rate returns the credential's price rate, 1 when it has none or it is
// not valid.
func (c *Credential) Rate() toll.Factor {
	if c == nil {
		return toll.One
	}
	f, err := ParsePriceRate(c.PriceRate)
	if err != nil {
		return toll.One
	}
	return f
}

// Scale returns an amount times a factor, rounded half away from zero to
// a nano-dollar; one that does not fit an Amount is the largest one.
func Scale(a toll.Amount, f toll.Factor) toll.Amount {
	if f == toll.One || a == 0 {
		return a
	}
	neg := (a < 0) != (f < 0)
	ua, uf := abs64(int64(a)), abs64(int64(f))
	hi, lo := bits.Mul64(ua, uf)
	lo, carry := bits.Add64(lo, uint64(toll.One)/2, 0)
	hi += carry
	if hi >= uint64(toll.One) {
		return saturate(neg)
	}
	q, _ := bits.Div64(hi, lo, uint64(toll.One))
	if q > math.MaxInt64 {
		return saturate(neg)
	}
	if neg {
		return -toll.Amount(q)
	}
	return toll.Amount(q)
}

func abs64(v int64) uint64 {
	if v < 0 {
		return uint64(-v)
	}
	return uint64(v)
}

func saturate(neg bool) toll.Amount {
	if neg {
		return -math.MaxInt64
	}
	return math.MaxInt64
}

// SpendCap caps what a credential spends in a window: requests it serves
// cost the model's price times its price rate, and once their cost in the
// current window reaches Amount the credential rests until the window
// renews.
type SpendCap struct {
	// Amount is the cap in dollars, a decimal string above zero.
	Amount string `json:"amount"`
	// Window is "day", "week" or "month", calendar windows in the time
	// zone of budgets, or a rolling duration such as "5h", as a budget
	// limit's window.
	Window string `json:"window"`
}

// Validate checks the cap and puts its amount in canonical form.
func (c *SpendCap) Validate() error {
	a, err := toll.ParseAmount(strings.TrimSpace(c.Amount))
	if err != nil || a <= 0 {
		return domain.Invalid("spend_cap.amount", `must be a number of dollars above 0, such as "25"`)
	}
	c.Amount = a.String()
	if _, err := (spend.Limit{Window: c.Window}).BudgetWindow(); err != nil {
		return domain.Invalid("spend_cap.window", err.(*domain.FieldError).Msg)
	}
	return nil
}

// Max returns the cap's amount, zero when it is not valid.
func (c SpendCap) Max() toll.Amount {
	a, err := toll.ParseAmount(strings.TrimSpace(c.Amount))
	if err != nil {
		return 0
	}
	return a
}

// CapSpan is the stretch of time a spend cap counts at a moment: N
// buckets of Bucket from From. A calendar window is one bucket from its
// start to its end; a rolling window is twelve buckets of a twelfth of
// it, truncated to a second, the last holding the moment, as a budget's
// rolling window counts.
type CapSpan struct {
	From   time.Time
	Bucket time.Duration
	N      int
	// Rolling says the window is a rolling duration.
	Rolling bool
}

// End is when the span's last bucket ends.
func (s CapSpan) End() time.Time { return s.From.Add(time.Duration(s.N) * s.Bucket) }

// Span returns the span the cap counts at now, calendar windows in loc.
func (c SpendCap) Span(now time.Time, loc *time.Location) (CapSpan, bool) {
	w, err := (spend.Limit{Window: c.Window}).BudgetWindow()
	if err != nil {
		return CapSpan{}, false
	}
	if d := w.Duration(); d > 0 {
		size := (d / 12).Truncate(time.Second)
		last := now.Truncate(size)
		return CapSpan{From: last.Add(-11 * size), Bucket: size, N: 12, Rolling: true}, true
	}
	if loc == nil {
		loc = time.UTC
	}
	t := now.In(loc)
	y, m, d := t.Date()
	var from, next time.Time
	switch w.String() {
	case "day":
		from, next = time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	case "week":
		back := (int(t.Weekday()) + 6) % 7
		from, next = time.Date(y, m, d-back, 0, 0, 0, 0, loc), time.Date(y, m, d-back+7, 0, 0, 0, 0, loc)
	default:
		from, next = time.Date(y, m, 1, 0, 0, 0, 0, loc), time.Date(y, m+1, 1, 0, 0, 0, 0, loc)
	}
	return CapSpan{From: from, Bucket: next.Sub(from), N: 1}, true
}

// Settle sums what each bucket of the span spent and, when the sum
// reaches max, says until when the cap holds: the end of a calendar
// window, or when enough of a rolling window's oldest buckets leave it
// that the rest is under max. until is zero when the cap does not hold.
func (s CapSpan) Settle(buckets []toll.Amount, max toll.Amount) (spent toll.Amount, until time.Time) {
	for _, b := range buckets {
		spent += b
	}
	if max <= 0 || spent < max {
		return spent, time.Time{}
	}
	if !s.Rolling {
		return spent, s.End()
	}
	left := spent
	for i := range s.N {
		if i < len(buckets) {
			left -= buckets[i]
		}
		if left < max {
			// Bucket i leaves the window twelve buckets after it starts.
			return spent, s.From.Add(time.Duration(i+s.N) * s.Bucket)
		}
	}
	return spent, s.End().Add(time.Duration(s.N) * s.Bucket)
}

// Model lists bound a provider's model list.
const (
	MaxModels      = 2000
	MaxModelLength = 256
)

// NormalizeModels trims the names of a model list, drops the empty ones
// and the repeated ones, keeping the first, and keeps the order.
func NormalizeModels(list []string) []string {
	if list == nil {
		return nil
	}
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, m := range list {
		m = strings.TrimSpace(m)
		if m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// validateModels checks a provider's model list.
func validateModels(list []string) error {
	if len(list) > MaxModels {
		return domain.Invalid("models", "must list at most 2000 models")
	}
	for _, m := range list {
		switch {
		case strings.TrimSpace(m) == "":
			return domain.Invalid("models", "must not hold an empty name")
		case len(m) > MaxModelLength:
			return domain.Invalid("models", "a model name must be at most 256 bytes")
		case strings.ContainsAny(m, "\x00\r\n\t"):
			return domain.Invalid("models", "a model name must not contain control characters")
		}
	}
	return nil
}
