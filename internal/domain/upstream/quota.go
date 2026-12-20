package upstream

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
)

// The quota readers: the vendors' documented balance and allowance
// endpoints, a sub2api relay's usage endpoint, and a generic JSON reader.
const (
	QuotaDeepSeek    = "deepseek"
	QuotaMoonshot    = "moonshot"
	QuotaOpenRouter  = "openrouter"
	QuotaSiliconFlow = "siliconflow"
	QuotaMiniMax     = "minimax"
	QuotaSub2API     = "sub2api"
	// QuotaGrok reads a Grok subscription's credit use in its period
	// from the Grok CLI's chat proxy.
	QuotaGrok = "grok"
	// QuotaZhipu reads a GLM Coding Plan's five-hour, weekly and monthly
	// tool allowances from Zhipu's (or Z.ai's) monitor endpoint.
	QuotaZhipu = "zhipu"
	// QuotaKimi reads a Kimi Code plan's windows.
	QuotaKimi = "kimi"
	// QuotaNewAPI reads a new-api or one-api relay key's limit and use
	// from the OpenAI-style dashboard billing endpoints.
	QuotaNewAPI = "newapi"
	QuotaJSON   = "json"
	// QuotaOff turns off a reader the provider's preset declares.
	QuotaOff = "off"
)

// QuotaKinds lists the readers.
var QuotaKinds = []string{QuotaDeepSeek, QuotaMoonshot, QuotaOpenRouter, QuotaSiliconFlow, QuotaMiniMax, QuotaGrok, QuotaZhipu, QuotaKimi, QuotaSub2API, QuotaNewAPI, QuotaJSON, QuotaOff}

// QuotaSource says how weir reads what a provider's credentials have
// left: a balance, and allowance windows that renew, such as a coding
// plan's five hours and week. weir reads each credential with its own
// secret.
type QuotaSource struct {
	// Kind is the reader, one of QuotaKinds.
	Kind string `json:"kind"`
	// URL is the endpoint to read; empty uses the reader's, from the
	// provider's endpoints. The json reader needs one.
	URL string `json:"url,omitempty"`
	// Auth is how the json reader sends the credential: "bearer", the
	// default, "x-api-key" or "none".
	Auth string `json:"auth,omitempty"`
	// Windows are the json reader's allowance windows.
	Windows []QuotaPaths `json:"windows,omitempty"`
	// Balance is the json reader's path to a balance.
	Balance string `json:"balance,omitempty"`
	// Currency or unit of the balance, for display.
	Currency string `json:"currency,omitempty"`
	// Interval is how often the credentials are read, such as "10m";
	// empty uses quota.refresh.
	Interval string `json:"interval,omitempty"`
	// LowBalance is the balance below which a provider.balance_low alert
	// is sent; zero sends none.
	LowBalance float64 `json:"low_balance,omitempty"`
}

// QuotaAuth is how a quota read authenticates: the credential's secret,
// or the current access token of a linked account, and the headers the
// vendor wants besides, such as the ChatGPT account of a plan.
type QuotaAuth struct {
	Token   string
	Headers map[string]string
}

// QuotaPaths locate one allowance window in a JSON answer. A path is
// members and array indexes joined by dots, such as "data.used" or
// "limits.0.used"; "rate_limits[window=5h].used" takes the element of an
// array whose member window is "5h". Remaining stands for Used when Used
// is not given: used is the limit less what remains.
type QuotaPaths struct {
	// Name names the window, such as "5h", "day", "week" or "month";
	// a duration or one of those names gives its span.
	Name      string `json:"name"`
	Used      string `json:"used,omitempty"`
	Remaining string `json:"remaining,omitempty"`
	Limit     string `json:"limit"`
	// Reset is the path to when the window renews: an RFC 3339 time or
	// Unix seconds or milliseconds.
	Reset string `json:"reset,omitempty"`
	Unit  string `json:"unit,omitempty"`
}

// Validate checks the source.
func (q *QuotaSource) Validate() error {
	if !slices.Contains(QuotaKinds, q.Kind) {
		return domain.Invalid("quota.kind", "must be one of "+strings.Join(QuotaKinds, ", "))
	}
	if q.URL != "" && !strings.HasPrefix(q.URL, "http://") && !strings.HasPrefix(q.URL, "https://") {
		return domain.Invalid("quota.url", "must be an http or https URL")
	}
	switch q.Auth {
	case "", "bearer", "x-api-key", "none":
	default:
		return domain.Invalid("quota.auth", `must be "bearer", "x-api-key" or "none"`)
	}
	if q.Interval != "" {
		if d, err := time.ParseDuration(q.Interval); err != nil || d < time.Minute {
			return domain.Invalid("quota.interval", "must be a duration of at least 1m")
		}
	}
	if q.LowBalance < 0 {
		return domain.Invalid("quota.low_balance", "must not be negative")
	}
	if q.Kind != QuotaJSON {
		if len(q.Windows) > 0 || q.Balance != "" {
			return domain.Invalid("quota.windows", "only the json reader takes paths")
		}
		return nil
	}
	if q.URL == "" {
		return domain.Invalid("quota.url", "the json reader needs a URL")
	}
	if len(q.Windows) == 0 && q.Balance == "" {
		return domain.Invalid("quota.windows", "the json reader needs windows or a balance path")
	}
	for i, w := range q.Windows {
		field := "quota.windows[" + strconv.Itoa(i) + "]"
		if w.Name == "" || w.Limit == "" || (w.Used == "" && w.Remaining == "") {
			return domain.Invalid(field, "needs a name, a limit path and a used or remaining path")
		}
	}
	return nil
}

// QuotaWindow is an allowance that renews, as a reader saw it.
type QuotaWindow struct {
	// Name is the window's name, such as "5h" or "week".
	Name  string  `json:"name"`
	Used  float64 `json:"used"`
	Limit float64 `json:"limit"`
	// Unit is what Used and Limit count, such as "USD" or "%".
	Unit string `json:"unit,omitempty"`
	// ResetsAt is when the window renews, if the reader knows.
	ResetsAt *time.Time `json:"resets_at,omitempty"`
	// Span is the window's length in seconds, if known.
	Span int64 `json:"span,omitempty"`
}

// Share is the part of the window used, 0 to 1 or more.
func (w QuotaWindow) Share() float64 {
	if w.Limit <= 0 {
		return 0
	}
	return w.Used / w.Limit
}

// Spent reports whether the window is used up and not yet renewed at t.
func (w QuotaWindow) Spent(t time.Time) bool {
	return w.Limit > 0 && w.Used >= w.Limit && (w.ResetsAt == nil || t.Before(*w.ResetsAt))
}

// SpanOf is the length of a window named like "5h", "1d", "day", "week" or
// "month"; zero when the name says nothing.
func SpanOf(name string) time.Duration {
	switch strings.ToLower(name) {
	case "day", "daily", "1d":
		return 24 * time.Hour
	case "week", "weekly", "7d":
		return 7 * 24 * time.Hour
	case "month", "monthly", "30d":
		return 30 * 24 * time.Hour
	}
	if d, err := time.ParseDuration(name); err == nil && d > 0 {
		return d
	}
	return 0
}

// Quota is what weir last read of one credential's balance and windows.
type Quota struct {
	ProviderID uuid.UUID `json:"provider_id"`
	// CredentialID is the credential's ID, or the provider's for a
	// provider without credentials.
	CredentialID uuid.UUID `json:"credential_id"`
	// Provider and Credential name them, for display.
	Provider   string        `json:"provider,omitempty"`
	Credential string        `json:"credential,omitempty"`
	Windows    []QuotaWindow `json:"windows,omitempty"`
	// Balance is the money or credits left, if the reader tells.
	Balance  *float64 `json:"balance,omitempty"`
	Currency string   `json:"currency,omitempty"`
	// Available is false when the vendor says the credential cannot be
	// used for want of balance.
	Available *bool `json:"available,omitempty"`
	// Estimated says the balance is weir's estimate: an admin's balance
	// less what the credential spent since. An estimated balance never
	// rests the credential.
	Estimated bool `json:"estimated,omitempty"`
	// LowBalance is the balance under which provider.balance_low alerts,
	// from the quota source or the admin's balance; nil alerts never.
	LowBalance *float64 `json:"low_balance,omitempty"`
	// Plan is the subscription plan the vendor reports, such as "plus",
	// "pro" or "max".
	Plan string `json:"plan,omitempty"`
	// ReadAt is when the windows and balance were read.
	ReadAt *time.Time `json:"read_at,omitempty"`
	// Error is why the last read failed, and ErrorAt when; a failed
	// read keeps the last good windows but they no longer steer routing.
	Error   string     `json:"error,omitempty"`
	ErrorAt *time.Time `json:"error_at,omitempty"`
}

// Known reports whether the last read succeeded.
func (q *Quota) Known() bool { return q.ReadAt != nil && q.Error == "" }

// Exhausted reports whether the credential has nothing left at t: a
// window used up and not renewed, a balance of zero or less, or the
// vendor saying so. until is when the latest spent window renews, zero
// when no renewal is known (the credential rests until a read finds
// something left). A failed or missing read is never exhausted.
func (q *Quota) Exhausted(t time.Time) (bool, time.Time) {
	if !q.Known() {
		return false, time.Time{}
	}
	spent, until, unknown := false, time.Time{}, false
	for _, w := range q.Windows {
		if !w.Spent(t) {
			continue
		}
		spent = true
		if w.ResetsAt == nil {
			unknown = true
		} else if w.ResetsAt.After(until) {
			until = *w.ResetsAt
		}
	}
	if q.Balance != nil && *q.Balance <= 0 && !q.Estimated || q.Available != nil && !*q.Available {
		spent, unknown = true, true
	}
	if unknown {
		until = time.Time{}
	}
	return spent, until
}

// Rank ranks a credential for the quota strategy by its tier: tier 0 has
// a window that renews and is under QuotaHigh on every window, tier 1 has
// no renewal known (no windows, a balance only, or an unknown or failed
// read), and tier 2 has a window at QuotaHigh or more. Within tier 0 the
// renewal of the decisive window ranks, to the hour; within tier 2 the
// largest share used.
func (q *Quota) Rank(t time.Time) (tier int, renewal time.Time, share float64) {
	if !q.Known() {
		return 1, time.Time{}, 0
	}
	var decisive *QuotaWindow
	for i := range q.Windows {
		w := &q.Windows[i]
		if w.Limit <= 0 || w.ResetsAt == nil || !w.ResetsAt.After(t) {
			share = max(share, w.Share())
			continue
		}
		share = max(share, w.Share())
		switch {
		case decisive == nil:
			decisive = w
		case w.Span > decisive.Span:
			decisive = w
		case w.Span == decisive.Span && w.ResetsAt.After(*decisive.ResetsAt):
			decisive = w
		}
	}
	switch {
	case share >= QuotaHigh:
		return 2, time.Time{}, share
	case decisive == nil:
		return 1, time.Time{}, share
	}
	return 0, decisive.ResetsAt.Truncate(time.Hour), share
}

// QuotaHigh is the share of a window from which the quota strategy puts
// a credential behind those with more left.
const QuotaHigh = 0.9

// String summarizes the windows and balance, for alerts and logs.
func (q *Quota) String() string {
	var parts []string
	for _, w := range q.Windows {
		s := fmt.Sprintf("%s %.0f%% used", w.Name, w.Share()*100)
		if w.ResetsAt != nil {
			s += ", renews " + w.ResetsAt.UTC().Format(time.RFC3339)
		}
		parts = append(parts, s)
	}
	if q.Balance != nil {
		s := fmt.Sprintf("balance %g %s", *q.Balance, q.Currency)
		if q.Estimated {
			s += " (estimated)"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}
