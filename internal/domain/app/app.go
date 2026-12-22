// Package app owns a client's identity and grants to public model aliases.
package app

import (
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
)

var DefaultID = uuid.UUID{6: 0x40, 8: 0x80, 15: 1}

type Application struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Disabled bool      `json:"disabled"`
	Allowed  []string  `json:"allowed"`
	// AllowedProviders grants access to provider IDs. A single * grants all.
	AllowedProviders []string `json:"allowed_providers"`
	MaxConcurrency   int      `json:"max_concurrency,omitempty"`
	// SafetyPolicy is the content policy of the application's requests,
	// by ID; nil for none.
	SafetyPolicy *uuid.UUID `json:"safety_policy,omitempty"`
	WardIssuer   string     `json:"ward_issuer,omitempty"`
	WardAppID    string     `json:"ward_app_id,omitempty"`
	Revision     int64      `json:"revision"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (a Application) Validate() error {
	if err := domain.ValidateName("name", a.Name); err != nil {
		return err
	}
	if err := domain.ValidateConcurrency(a.MaxConcurrency); err != nil {
		return err
	}
	if _, err := uuid.Parse(a.Name); err == nil || strings.Contains(a.Name, "/") || strings.TrimSpace(a.Name) != a.Name || a.Name == "." || a.Name == ".." {
		return domain.Invalid("name", "use a distinct application name without slashes or surrounding spaces")
	}
	if (a.WardIssuer == "") != (a.WardAppID == "") {
		return domain.Invalid("ward_app_id", "set or clear both Ward fields")
	}
	if a.WardIssuer != "" {
		u, err := url.Parse(a.WardIssuer)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
			return domain.Invalid("ward_issuer", "expected an HTTPS issuer or HTTP on loopback")
		}
	}
	seen := map[string]bool{}
	for _, alias := range a.Allowed {
		name := strings.ToLower(alias)
		if name == "" || name != strings.TrimSpace(name) || seen[name] || strings.ContainsAny(name, "\r\n\t\x00") || (name == "*" && len(a.Allowed) > 1) {
			return domain.Invalid("allowed", "use distinct public aliases or a single *")
		}
		seen[name] = true
	}
	providers := map[uuid.UUID]bool{}
	for _, ref := range a.AllowedProviders {
		if ref == "*" && len(a.AllowedProviders) == 1 {
			break
		}
		id, err := uuid.Parse(ref)
		if err != nil || id == (uuid.UUID{}) || ref != id.String() || providers[id] {
			return domain.Invalid("allowed_providers", "use distinct provider UUIDs or a single *")
		}
		providers[id] = true
	}
	return nil
}

// Allows matches exact public names. Only the standalone wildcard grants all.
func (a Application) Allows(alias string) bool {
	if a.Disabled {
		return false
	}
	for _, grant := range a.Allowed {
		if grant == "*" || strings.EqualFold(grant, alias) {
			return true
		}
	}
	return false
}

// LimitsProviders reports whether inference is restricted to specific providers.
func (a Application) LimitsProviders() bool {
	return a.AllowedProviders != nil && !slices.Equal(a.AllowedProviders, []string{"*"})
}

// AllowsProvider checks a stable provider identity, independent of its name.
func (a Application) AllowsProvider(id uuid.UUID) bool {
	return !a.LimitsProviders() || slices.Contains(a.AllowedProviders, id.String())
}
