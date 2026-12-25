package alert

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/toll"
)

// ProviderDisabledEvent tells that a provider was turned off.
func ProviderDisabledEvent(provider, reason string) Event {
	return Event{Type: ProviderDisabled, Text: fmt.Sprintf("provider %s disabled: %s", provider, reason), Severity: Critical,
		Data: map[string]any{"provider": provider, "reason": reason}}
}

// ProviderRecoveredEvent tells that a provider was turned on again.
func ProviderRecoveredEvent(provider string) Event {
	return Event{Type: ProviderRecovered, Text: fmt.Sprintf("provider %s enabled again", provider), Resolved: true,
		Data: map[string]any{"provider": provider}}
}

// CredentialDisabledEvent tells that a credential of a provider was
// turned off.
func CredentialDisabledEvent(provider, credential, reason string) Event {
	return Event{Type: CredentialDisabled, Text: fmt.Sprintf("credential %s of provider %s disabled: %s", credential, provider, reason), Severity: Warning,
		Data: map[string]any{"provider": provider, "credential": credential, "reason": reason}}
}

// CredentialRecoveredEvent tells that a credential of a provider was
// turned on again.
func CredentialRecoveredEvent(provider, credential string) Event {
	return Event{Type: CredentialRecovered, Text: fmt.Sprintf("credential %s of provider %s enabled again", credential, provider), Resolved: true,
		Data: map[string]any{"provider": provider, "credential": credential}}
}

// CatalogChangedEvent tells that a catalog sync added, removed or repriced
// models.
func CatalogChangedEvent(summary string, changes map[string]any) Event {
	return Event{Type: CatalogChanged, Text: "model catalog changed: " + summary, Severity: Info, Data: changes}
}

// BudgetThresholdEvent tells that a subject spent a share of a limit in a
// window, once per window period and threshold.
func BudgetThresholdEvent(subject, name, window, period string, threshold int, spent, limit toll.Amount) Event {
	who := subject
	if name != "" {
		who = name + " (" + subject + ")"
	}
	severity := Warning
	if threshold >= 100 {
		severity = Critical
	}
	return Event{
		Type:     BudgetThreshold,
		Severity: severity,
		Text:     fmt.Sprintf("%s has spent %d%% of its %s budget: $%s of $%s", who, threshold, window, spent, limit),
		Data: map[string]any{"subject": subject, "name": name, "window": window, "period": period,
			"threshold": threshold, "spent": spent, "limit": limit},
		Once: fmt.Sprintf("budget|%s|%s|%s|%d", subject, window, period, threshold),
	}
}

// KeyExpiringEvent tells that a key expires soon, once per expiry.
func KeyExpiringEvent(keyID, keyName, member string, expires time.Time) Event {
	label := keyID
	if keyName != "" {
		label = keyName + " (" + keyID + ")"
	}
	return Event{
		Type: KeyExpiring,
		Text: fmt.Sprintf("key %s of %s expires at %s", label, member, expires.UTC().Format(time.RFC3339)),
		Data: map[string]any{"key_id": keyID, "key_name": keyName, "member": member, "expires_at": expires.UTC()},
		Once: fmt.Sprintf("key|%s|%d", keyID, expires.Unix()),
	}
}

// QuotaLowEvent tells that a credential used a share of an allowance
// window, once per window and renewal.
func QuotaLowEvent(provider, credential, window string, percent int, used, limit float64, unit string, resets *time.Time) Event {
	text := fmt.Sprintf("provider %s credential %s has used %d%% of its %s allowance (%g of %g %s)", provider, credential, percent, window, used, limit, unit)
	data := map[string]any{"provider": provider, "credential": credential, "window": window, "percent": percent,
		"used": used, "limit": limit, "unit": unit}
	once := "none"
	if resets != nil {
		text += "; it renews at " + resets.UTC().Format(time.RFC3339)
		data["resets_at"] = resets.UTC()
		once = strconv.FormatInt(resets.Unix(), 10)
	}
	return Event{Type: QuotaLow, Text: text, Data: data, Once: fmt.Sprintf("quota|%s|%s|%s|%s", provider, credential, window, once)}
}

// BalanceLowEvent tells that a credential's balance fell below a
// threshold, at most once a day. estimated says the balance is an
// admin's less what weir counted spent since.
func BalanceLowEvent(provider, credential string, balance, threshold float64, currency string, estimated bool, day string) Event {
	text := fmt.Sprintf("provider %s credential %s has a balance of %.2f %s, below %g", provider, credential, balance, currency, threshold)
	if estimated {
		text = fmt.Sprintf("provider %s credential %s has an estimated balance of %.2f %s, below %g", provider, credential, balance, currency, threshold)
	}
	return Event{
		Type: BalanceLow,
		Text: text,
		Data: map[string]any{"provider": provider, "credential": credential, "balance": balance, "threshold": threshold, "currency": currency,
			"estimated": estimated},
		Once: fmt.Sprintf("balance|%s|%s|%s", provider, credential, day),
	}
}

// CredentialSpendCappedEvent tells that a credential spent its cap in a
// window and rests until it renews, once per renewal.
func CredentialSpendCappedEvent(provider, credential, window string, spent, limit toll.Amount, until time.Time) Event {
	return Event{
		Type:     CredentialSpendCapped,
		Severity: Warning,
		Text: fmt.Sprintf("credential %s of provider %s has spent $%s of its %s cap of $%s; it rests until %s",
			credential, provider, spent, window, limit, until.UTC().Format(time.RFC3339)),
		Data: map[string]any{"provider": provider, "credential": credential, "window": window, "spent": spent, "limit": limit,
			"capped_until": until.UTC()},
		Once: fmt.Sprintf("spendcap|%s|%s|%s|%d", provider, credential, window, until.Unix()),
	}
}

// CredentialOutOfCreditEvent tells that a vendor wants a credential's
// account paid for before it serves a model, at most once a day.
func CredentialOutOfCreditEvent(provider, credential, model, reason, day string) Event {
	who := "provider " + provider
	if credential != "" {
		who = fmt.Sprintf("credential %s of provider %s", credential, provider)
	}
	return Event{
		Type:     CredentialOutOfCredit,
		Severity: Critical,
		Text:     fmt.Sprintf("%s is out of credit for model %s, which it does not serve until the account is paid for: %s", who, model, reason),
		Data:     map[string]any{"provider": provider, "credential": credential, "model": model, "reason": reason},
		Once:     fmt.Sprintf("credit|%s|%s|%s|%s", provider, credential, model, day),
	}
}

// ProxyDownEvent tells that a pool proxy is down and the providers that
// use it take no requests, once per outage.
func ProxyDownEvent(id, proxy, reason string, providers []string, since time.Time) Event {
	severity, text := Critical, fmt.Sprintf("proxy %s is down: %s", proxy, reason)
	if len(providers) == 0 {
		severity = Warning
	} else {
		text += fmt.Sprintf("; providers %s take no requests until it is back", strings.Join(providers, ", "))
	}
	return Event{
		Type: ProxyDown, Text: text, Severity: severity,
		Data: map[string]any{"proxy": proxy, "error": reason, "providers": providers, "down_since": since.UTC()},
		Once: fmt.Sprintf("proxy|%s|down|%d", id, since.UnixNano()),
	}
}

// ProxyRecoveredEvent tells that a pool proxy is up again, once per
// outage.
func ProxyRecoveredEvent(id, proxy string, providers []string, since time.Time) Event {
	text := fmt.Sprintf("proxy %s is up again", proxy)
	if len(providers) > 0 {
		text += fmt.Sprintf("; providers %s take requests again", strings.Join(providers, ", "))
	}
	return Event{
		Type: ProxyRecovered, Text: text, Resolved: true,
		Data: map[string]any{"proxy": proxy, "providers": providers, "down_since": since.UTC()},
		Once: fmt.Sprintf("proxy|%s|up|%d", id, since.UnixNano()),
	}
}
