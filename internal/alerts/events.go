package alerts

import (
	"fmt"
	"time"

	"github.com/luminyra/toll"
)

// ProviderDisabledEvent tells that a provider was turned off.
func ProviderDisabledEvent(provider, reason string) Event {
	return Event{Type: ProviderDisabled, Text: fmt.Sprintf("provider %s disabled: %s", provider, reason),
		Data: map[string]any{"provider": provider, "reason": reason}}
}

// ProviderRecoveredEvent tells that a provider was turned on again.
func ProviderRecoveredEvent(provider string) Event {
	return Event{Type: ProviderRecovered, Text: fmt.Sprintf("provider %s enabled again", provider),
		Data: map[string]any{"provider": provider}}
}

// CredentialDisabledEvent tells that a credential of a provider was
// turned off.
func CredentialDisabledEvent(provider, credential, reason string) Event {
	return Event{Type: CredentialDisabled, Text: fmt.Sprintf("credential %s of provider %s disabled: %s", credential, provider, reason),
		Data: map[string]any{"provider": provider, "credential": credential, "reason": reason}}
}

// CredentialRecoveredEvent tells that a credential of a provider was
// turned on again.
func CredentialRecoveredEvent(provider, credential string) Event {
	return Event{Type: CredentialRecovered, Text: fmt.Sprintf("credential %s of provider %s enabled again", credential, provider),
		Data: map[string]any{"provider": provider, "credential": credential}}
}

// CatalogChangedEvent tells that a catalog sync added, removed or repriced
// models.
func CatalogChangedEvent(summary string, changes map[string]any) Event {
	return Event{Type: CatalogChanged, Text: "model catalog changed: " + summary, Data: changes}
}

// BudgetThresholdEvent tells that a subject spent a share of a limit in a
// window, once per window period and threshold.
func BudgetThresholdEvent(subject, name, window, period string, threshold int, spent, limit toll.Amount) Event {
	who := subject
	if name != "" {
		who = name + " (" + subject + ")"
	}
	return Event{
		Type: BudgetThreshold,
		Text: fmt.Sprintf("%s has spent %d%% of its %s budget: $%s of $%s", who, threshold, window, spent, limit),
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
