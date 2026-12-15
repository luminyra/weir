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
	Events    []string  `json:"events,omitempty"`
	Disabled  bool      `json:"disabled,omitempty"`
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
