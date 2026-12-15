// Package app owns a client's identity and grants to public model aliases.
package app

import (
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
)

var DefaultID = uuid.UUID{6: 0x40, 8: 0x80, 15: 1}

type Application struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Disabled   bool      `json:"disabled"`
	Allowed    []string  `json:"allowed"`
	WardIssuer string    `json:"ward_issuer,omitempty"`
	WardAppID  string    `json:"ward_app_id,omitempty"`
	Revision   int64     `json:"revision"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (a Application) Validate() error {
	if err := domain.ValidateName("name", a.Name); err != nil {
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
	return nil
}

// Allows matches exact public names. Only the standalone wildcard grants all.
func (a Application) Allows(alias string) bool {
	if a.Disabled {
		return false
	}
	for _, grant := range a.Allowed {
		if grant == "*" || strings.ToLower(grant) == strings.ToLower(alias) {
			return true
		}
	}
	return false
}
