package gateways

import (
	"net/url"
	"slices"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Connection is how a release reaches a provider, as it was published. Its
// URLs, headers and proxies may hold secrets, so it is stored sealed, apart
// from the snapshot, and no API shows it.
type Connection struct {
	Preset    string            `json:"preset,omitempty"`
	Endpoints map[string]string `json:"endpoints,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Options   map[string]string `json:"options,omitempty"`
	Proxy     string            `json:"proxy,omitempty"`
	ProxyID   *uuid.UUID        `json:"proxy_id,omitempty"`
	// ProxyAddress is the address of the pool proxy, with its credentials.
	ProxyAddress string `json:"proxy_address,omitempty"`
}

// Connections are the connections of a release by provider ID.
type Connections map[string]Connection

// NewConnections returns the connections of providers, whose ProxyAddress
// must be filled in.
func NewConnections(providers []upstream.Provider) Connections {
	out := make(Connections, len(providers))
	for _, p := range providers {
		out[p.ID.String()] = Connection{p.Preset, p.Endpoints, p.Headers, p.Options, p.Proxy, p.ProxyID, p.ProxyAddress}
	}
	return out
}

// Live is what a release does not hold and takes from the database as it is.
type Live struct {
	Providers []upstream.Provider
	Proxies   []upstream.Proxy
	// Addresses are each [Address] that a provider had, live or published,
	// with a credential's present secret, beside the one it has now.
	Addresses map[uuid.UUID][]string
}

// withheld says why a credential takes no requests under a release.
const withheld = "its secret was entered for an unpublished address of the provider; publish that address, or restore the published one, to use it"

// apply points the live provider p at c. A credential goes only to an
// address its provider had with it: when an unpublished edit moved the
// provider, a secret entered since then is for the new address and is
// withheld from the published one. It reports whether that leaves the
// provider none of its credentials.
func (c Connection) apply(p *upstream.Provider, live Live) (stranded bool, err error) {
	now, err := Address(*p)
	if err != nil {
		return false, err
	}
	p.Preset, p.Endpoints, p.Headers, p.Options = c.Preset, c.Endpoints, c.Headers, c.Options
	p.Proxy, p.ProxyID, p.ProxyAddress, p.ProxyDown = c.Proxy, c.ProxyID, c.ProxyAddress, false
	published, err := Address(*p)
	if err != nil {
		return false, err
	}
	if c.ProxyID != nil {
		// The pool proxy's password rotates live, like a credential, and like
		// one only while the proxy is where it was published.
		for _, px := range live.Proxies {
			if px.ID != *c.ProxyID {
				continue
			}
			here, err := destination(px.Address())
			if err != nil {
				return false, err
			}
			if there, err := destination(c.ProxyAddress); err != nil {
				return false, err
			} else if here == there {
				p.ProxyAddress, p.ProxyDown = px.Address(), px.DownSince != nil
			}
		}
	}
	if now == published {
		return false, nil
	}
	p.Credentials, p.Credential = slices.Clone(p.Pool()), ""
	usable, kept := 0, 0
	for i := range p.Credentials {
		cred := &p.Credentials[i]
		if !slices.Contains(live.Addresses[cred.ID], published) {
			cred.Secret, cred.Problem = "", withheld
			kept++
		} else if cred.Problem == "" {
			usable++
		}
	}
	return kept > 0 && usable == 0, nil
}

// Address digests where p's credentials go: its endpoints, with what else
// decides their URLs, and the proxy on the way. Headers and the proxy's own
// credentials are not part of it.
func Address(p upstream.Provider) (string, error) {
	own, err := destination(p.Proxy)
	if err != nil {
		return "", err
	}
	pool, err := destination(p.ProxyAddress)
	if err != nil {
		return "", err
	}
	return digest([]any{p.Preset, p.Endpoints, p.Options, own, pool})
}

// destination is a proxy's address without its credentials.
func destination(address string) (string, error) {
	if address == "" {
		return "", nil
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", domain.Invalid("proxy", "invalid address")
	}
	u.User = nil
	return u.String(), nil
}
