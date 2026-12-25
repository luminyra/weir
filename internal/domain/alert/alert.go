// Package alert holds the webhooks that weir's alerts go to.
package alert

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
)

// Format is the payload an alert endpoint takes.
type Format string

// The alert formats: Standard Webhooks JSON, signed, and the text message
// of a chat bot's incoming webhook.
const (
	FormatStandard Format = "standard"
	FormatFeishu   Format = "feishu"
	FormatWeCom    Format = "wecom"
	FormatDingTalk Format = "dingtalk"
	FormatSlack    Format = "slack"
)

// Endpoint is a webhook that alerts go to.
type Endpoint struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	URL    string    `json:"url"`
	Format Format    `json:"format"`
	// Secret signs the requests: a Standard Webhooks secret (whsec_...),
	// or the signing secret of a Feishu or DingTalk bot. It is never
	// shown after it is set.
	Secret string `json:"secret,omitempty"`
	// Events lists the alert types the endpoint takes, exactly or as a
	// prefix ending in "*", such as "provider.*"; empty takes all.
	Events []string `json:"events,omitempty"`
	// Enabled turns the endpoint on; a disabled one is sent nothing.
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the endpoint's fields.
func (e *Endpoint) Validate() error {
	if err := domain.ValidateName("name", e.Name); err != nil {
		return err
	}
	u, err := url.Parse(e.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return domain.Invalid("url", "must be an http or https URL")
	}
	switch e.Format {
	case FormatStandard, FormatFeishu, FormatWeCom, FormatDingTalk, FormatSlack:
	default:
		return domain.Invalid("format", "must be standard, feishu, wecom, dingtalk or slack")
	}
	if e.Secret != "" && (e.Format == FormatWeCom || e.Format == FormatSlack) {
		return domain.Invalid("secret", "WeCom and Slack webhooks take no secret; the URL carries the credential")
	}
	for _, ev := range e.Events {
		if ev == "" || strings.ContainsAny(ev, " \t") {
			return domain.Invalid("events", fmt.Sprintf("%q is not an alert type", ev))
		}
	}
	return nil
}

// The alert types.
const (
	ProviderDisabled  = "provider.disabled"
	ProviderRecovered = "provider.recovered"
	// CredentialDisabled and CredentialRecovered concern one credential
	// of a provider's key pool.
	CredentialDisabled  = "credential.disabled"
	CredentialRecovered = "credential.recovered"
	BudgetThreshold     = "budget.threshold"
	KeyExpiring         = "key.expiring"
	CatalogChanged      = "catalog.changed"
	QuotaLow            = "provider.quota_low"
	BalanceLow          = "provider.balance_low"
	// CredentialSpendCapped tells that a credential reached its spend
	// cap and rests until its window renews.
	CredentialSpendCapped = "credential.spend_capped"
	// CredentialOutOfCredit tells that a vendor answered 402: a credential's
	// account has no credit left for a model, or no billing.
	CredentialOutOfCredit = "credential.out_of_credit"
	// ProxyDown and ProxyRecovered tell that a pool proxy failed its
	// background tests, which takes its providers out, and came back.
	ProxyDown      = "proxy.down"
	ProxyRecovered = "proxy.recovered"
	Test           = "alert.test"
)

// Severity is how urgent an alert is, from least to most.
type Severity string

// The severities.
const (
	Info     Severity = "info"
	Warning  Severity = "warning"
	Critical Severity = "critical"
)

// Event is one alert.
type Event struct {
	// Type is one of the alert types.
	Type string
	// Title is the headline the chat formats show. Empty means the
	// type's title.
	Title string
	// Text is a one-line summary for people, which the chat formats send.
	Text string
	// Severity colors the chat message. Empty means warning.
	Severity Severity
	// Resolved marks an alert that something is fine again.
	Resolved bool
	// Data is the alert's detail, which the standard format sends.
	Data map[string]any
	// Once, when set, sends the alert only the first time an alert with
	// the same value is emitted, such as a budget threshold per window.
	Once string
}
