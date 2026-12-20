package providers

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// CredentialChange sets the fields of a credential that are not nil.
type CredentialChange struct {
	Label          *string `json:"label"`
	Secret         *string `json:"secret"`
	Weight         *int    `json:"weight"`
	MaxConcurrency *int    `json:"max_concurrency"`
	MinInterval    *int    `json:"min_interval_ms"`
	SearchInterval *int    `json:"search_min_interval_ms"`
	Disabled       *bool   `json:"disabled"`
	DisabledReason *string `json:"disabled_reason"`
	// PriceRate sets the price rate; "" resets it to 1.
	PriceRate *string `json:"price_rate"`
	// SpendCap sets the spend cap when present; null removes it.
	SpendCap SpendCapChange `json:"spend_cap"`
}

// SpendCapChange is a credential's spend cap in a change: Set when the
// change names it, Cap nil when it removes it.
type SpendCapChange struct {
	Set bool
	Cap *upstream.SpendCap
}

// UnmarshalJSON reads a spend cap, or null.
func (c *SpendCapChange) UnmarshalJSON(data []byte) error {
	c.Set, c.Cap = true, nil
	if string(data) == "null" {
		return nil
	}
	var v upstream.SpendCap
	if err := json.Unmarshal(data, &v, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	c.Cap = &v
	return nil
}

// MarshalJSON writes the spend cap, or null.
func (c SpendCapChange) MarshalJSON() ([]byte, error) { return json.Marshal(c.Cap) }

// apply sets the change on c, noting who turned it off.
func (ch *CredentialChange) apply(c *upstream.Credential, actor access.Actor) {
	if ch.Label != nil {
		c.Label = *ch.Label
	}
	if ch.Secret != nil {
		c.Secret = *ch.Secret
		if c.Disabled && c.DisabledBy == upstream.DisabledAuto && ch.Disabled == nil {
			// A new secret is worth trying.
			c.Disabled, c.DisabledReason, c.DisabledBy = false, "", ""
		}
	}
	if ch.Weight != nil {
		c.Weight = *ch.Weight
	}
	if ch.MaxConcurrency != nil {
		c.MaxConcurrency = *ch.MaxConcurrency
	}
	if ch.MinInterval != nil {
		c.MinIntervalMillis = *ch.MinInterval
	}
	if ch.SearchInterval != nil {
		c.SearchMinIntervalMillis = *ch.SearchInterval
	}
	if ch.PriceRate != nil {
		c.PriceRate = *ch.PriceRate
	}
	if ch.SpendCap.Set {
		c.SpendCap = ch.SpendCap.Cap
	}
	if ch.Disabled != nil {
		switch {
		case *ch.Disabled && !c.Disabled:
			c.Disabled, c.DisabledBy, c.DisabledReason = true, upstream.DisabledAdmin, "disabled by "+actor.Name
		case !*ch.Disabled:
			c.Disabled, c.DisabledBy, c.DisabledReason = false, "", ""
		}
	}
	if ch.DisabledReason != nil && c.Disabled {
		c.DisabledReason = *ch.DisabledReason
	}
}

// credential returns a provider and one of its credentials, by ID or
// label.
func (s *Service) credential(ctx context.Context, ref, cred string) (upstream.Provider, upstream.Credential, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return p, upstream.Credential{}, err
	}
	for _, c := range p.Credentials {
		if c.ID.String() == cred || strings.EqualFold(c.Label, cred) {
			return p, c, nil
		}
	}
	return p, upstream.Credential{}, domain.ErrNotFound
}

// Credentials lists the credentials of the provider ref names, without
// their secrets.
func (s *Service) Credentials(ctx context.Context, ref string) ([]upstream.Credential, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return nil, err
	}
	list := s.shownAll(p.Credentials)
	if list == nil {
		list = []upstream.Credential{}
	}
	return list, nil
}

// Credential returns a credential of a provider without its secret.
func (s *Service) Credential(ctx context.Context, ref, cred string) (upstream.Credential, error) {
	_, c, err := s.credential(ctx, ref, cred)
	if err != nil {
		return upstream.Credential{}, err
	}
	return s.shown(c), nil
}

// shown is a credential as the API shows it: without its secret, and
// with what it spent in its cap's window and until when the cap holds.
func (s *Service) shown(c upstream.Credential) upstream.Credential {
	c.Secret, c.Spent, c.CappedUntil = "", "", nil
	if c.SpendCap == nil {
		return c
	}
	var spent toll.Amount
	if s.Runtime != nil {
		var until time.Time
		var ok bool
		if spent, until, ok = s.Runtime.SpendStatus(c); ok && !until.IsZero() {
			c.CappedUntil = &until
		}
	}
	c.Spent = spent.String()
	return c
}

// shownAll shows each of a list of credentials.
func (s *Service) shownAll(list []upstream.Credential) []upstream.Credential {
	if list == nil {
		return nil
	}
	out := make([]upstream.Credential, len(list))
	for i, c := range list {
		out[i] = s.shown(c)
	}
	return out
}

// CreateCredential adds a credential to the provider ref names; without
// a label it is the next "key-N".
func (s *Service) CreateCredential(ctx context.Context, actor access.Actor, ref string, ch CredentialChange) (upstream.Credential, error) {
	p, err := s.provider(ctx, ref)
	if err != nil {
		return upstream.Credential{}, err
	}
	if p.Preset == upstream.PresetCodex {
		return upstream.Credential{}, domain.Invalid("credential", "Codex uses the caller's ChatGPT sign-in")
	}
	if upstream.BrowserLinked(p.Preset) {
		return upstream.Credential{}, domain.Invalid("credential", "use browser authorization to link this account")
	}
	if p.Preset == upstream.PresetGrok {
		return upstream.Credential{}, domain.Invalid("credential", "link a Grok account by device authorization")
	}
	c := upstream.Credential{ProviderID: p.ID}
	if ch.Label == nil {
		c.Label = fmt.Sprintf("key-%d", len(p.Credentials)+1)
	}
	ch.apply(&c, actor)
	if err := s.Repo.CreateCredential(ctx, &c); err != nil {
		return upstream.Credential{}, err
	}
	s.Changes.Record(ctx, actor, "create", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label, "max_concurrency": c.MaxConcurrency,
		"min_interval_ms": c.MinIntervalMillis, "search_min_interval_ms": c.SearchMinIntervalMillis,
		"price_rate": c.PriceRate, "spend_cap": c.SpendCap})
	return s.shown(c), nil
}

// UpdateCredential changes a credential of a provider. Turning it off
// or on alerts.
func (s *Service) UpdateCredential(ctx context.Context, actor access.Actor, ref, cred string, ch CredentialChange) (upstream.Credential, error) {
	p, c, err := s.credential(ctx, ref, cred)
	if err != nil {
		return upstream.Credential{}, err
	}
	wasDisabled := c.Disabled
	if (upstream.BrowserLinked(p.Preset) || p.Preset == upstream.PresetGrok) && ch.Secret != nil {
		return upstream.Credential{}, domain.Invalid("credential", "use browser authorization to link this account")
	}
	ch.apply(&c, actor)
	if err := s.Repo.UpdateCredential(ctx, &c); err != nil {
		return upstream.Credential{}, err
	}
	s.Changes.Record(ctx, actor, "update", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label,
		"secret_changed": ch.Secret != nil, "disabled": c.Disabled, "max_concurrency": c.MaxConcurrency,
		"min_interval_ms": c.MinIntervalMillis, "search_min_interval_ms": c.SearchMinIntervalMillis,
		"price_rate": c.PriceRate, "spend_cap": c.SpendCap})
	switch {
	case wasDisabled && !c.Disabled:
		s.emit(ctx, alert.CredentialRecoveredEvent(p.Name, c.Label))
	case !wasDisabled && c.Disabled:
		s.emit(ctx, alert.CredentialDisabledEvent(p.Name, c.Label, c.DisabledReason))
	}
	return s.shown(c), nil
}

// DeleteCredential deletes a credential of a provider.
func (s *Service) DeleteCredential(ctx context.Context, actor access.Actor, ref, cred string) error {
	p, c, err := s.credential(ctx, ref, cred)
	if err != nil {
		return err
	}
	if err := s.Repo.DeleteCredential(ctx, c.ID); err != nil {
		return err
	}
	s.Changes.Record(ctx, actor, "delete", "credential", c.ID.String(), map[string]any{"provider": p.Name, "label": c.Label})
	return nil
}
