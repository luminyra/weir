package upstream

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
)

// ProxySchemes are the kinds of proxy weir sends upstream requests
// through: an HTTP proxy, reached in plain HTTP or over TLS, or a SOCKS5
// proxy, which resolves names itself with socks5h.
var ProxySchemes = []string{"http", "https", "socks5", "socks5h"}

// Proxy is a named upstream proxy that providers use by its ID, so that
// changing it changes every provider that uses it. Its password is sealed
// in the database and never returned by the admin API.
type Proxy struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// URL is the proxy's address, scheme://host:port, without credentials.
	URL         string `json:"url"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"`
	Description string `json:"description,omitempty"`
	// Check is the result of the last test.
	Check *ProxyCheck `json:"check,omitempty"`
	// Failures counts the tests that failed in a row.
	Failures int `json:"failures,omitzero"`
	// DownSince is when the proxy was found down, [ProxyDownAfter]
	// tests failing in a row; nil while it is up or untested. The
	// providers that use a down proxy take no requests.
	DownSince *time.Time `json:"down_since,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// ProxyCheck is what a test of a proxy found.
type ProxyCheck struct {
	At        time.Time `json:"at"`
	OK        bool      `json:"ok"`
	LatencyMS int64     `json:"latency_ms,omitzero"`
	// IP is the address the far side saw: the proxy's exit.
	IP      string `json:"ip,omitempty"`
	Country string `json:"country,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ProxyDownAfter is how many tests of a proxy must fail in a row before
// it is down; one success brings it back.
const ProxyDownAfter = 2

// The states of a proxy.
const (
	ProxyUp      = "up"
	ProxyDown    = "down"
	ProxyUnknown = "unknown"
)

// State says whether the proxy is up, down or not tested yet.
func (p *Proxy) State() string {
	switch {
	case p.DownSince != nil:
		return ProxyDown
	case p.Check == nil:
		return ProxyUnknown
	}
	return ProxyUp
}

// ProxyMove is a proxy going down or coming back up after a test.
type ProxyMove struct {
	// To is [ProxyDown] or [ProxyUp]; empty when the proxy stayed where
	// it was.
	To string
	// Since is when the proxy went down: at this test, or, coming back
	// up, at the test that took it down.
	Since time.Time
}

// Observe records a test of the proxy and says whether it moved: a proxy
// goes down after [ProxyDownAfter] failures in a row and comes back up
// after one success, so a single lost test does not take its providers
// out.
func (p *Proxy) Observe(c ProxyCheck) ProxyMove {
	p.Check = &c
	if c.OK {
		p.Failures = 0
		if p.DownSince != nil {
			since := *p.DownSince
			p.DownSince = nil
			return ProxyMove{To: ProxyUp, Since: since}
		}
		return ProxyMove{}
	}
	p.Failures++
	if p.DownSince == nil && p.Failures >= ProxyDownAfter {
		at := c.At
		p.DownSince = &at
		return ProxyMove{To: ProxyDown, Since: at}
	}
	return ProxyMove{}
}

// ResetHealth forgets the tests of what the proxy was, when its address
// or credentials change.
func (p *Proxy) ResetHealth() {
	p.Check, p.Failures, p.DownSince = nil, 0, nil
}

// Validate checks the proxy's fields.
func (p *Proxy) Validate() error {
	if err := domain.ValidateName("name", p.Name); err != nil {
		return err
	}
	if err := ValidateProxyURL(p.URL); err != nil {
		return err
	}
	u, _ := url.Parse(p.URL)
	if u.User != nil {
		return domain.Invalid("url", "give the username and password apart from the URL")
	}
	if p.Password != "" && p.Username == "" {
		return domain.Invalid("username", "is required with a password")
	}
	if len(p.Username) > 256 || len(p.Password) > 256 || len(p.Description) > 1024 {
		return domain.Invalid("password", "username and password must be at most 256 bytes, the description 1024")
	}
	return nil
}

// Address is the proxy's URL with its credentials, for the HTTP client.
func (p *Proxy) Address() string {
	if p.Username == "" {
		return p.URL
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return p.URL
	}
	if p.Password != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	} else {
		u.User = url.User(p.Username)
	}
	return u.String()
}

// ValidateProxyURL checks a proxy address: one of [ProxySchemes], a host
// and nothing past the port.
func ValidateProxyURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return domain.Invalid("url", "must be a URL such as http://127.0.0.1:7890 or socks5://proxy:1080")
	}
	scheme := strings.ToLower(u.Scheme)
	ok := false
	for _, s := range ProxySchemes {
		ok = ok || s == scheme
	}
	if !ok {
		return domain.Invalid("url", fmt.Sprintf("scheme must be one of %s", strings.Join(ProxySchemes, ", ")))
	}
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return domain.Invalid("url", "must have no path or query")
	}
	return nil
}

// ProxyMask stands for the password of a provider's own proxy URL where the
// admin API shows it.
const ProxyMask = "***"

// MaskProxy returns a proxy URL with its password, if it has one, masked.
func MaskProxy(s string) string {
	head, password, tail := cutPassword(s)
	if password == "" {
		return s
	}
	return head + ProxyMask + tail
}

// UnmaskProxy returns the proxy URL s with the password of the stored one
// where s has it masked, as someone who read the URL sends it back. The
// stored password goes to no other address or user than its own.
func UnmaskProxy(s, stored string) (string, error) {
	head, password, tail := cutPassword(s)
	if password != ProxyMask {
		return s, nil
	}
	if oldHead, old, oldTail := cutPassword(stored); old != "" && head == oldHead && tail == oldTail {
		return stored, nil
	}
	return "", domain.Invalid("proxy", "enter the password again, as the address or user changed")
}

// cutPassword cuts a URL around the password in it, which is empty when it
// has none.
func cutPassword(s string) (head, password, tail string) {
	start := strings.Index(s, "://")
	if start < 0 {
		return s, "", ""
	}
	start += len("://")
	end := len(s)
	if i := strings.IndexAny(s[start:], "/?#"); i >= 0 {
		end = start + i
	}
	at := strings.LastIndexByte(s[start:end], '@')
	if at < 0 {
		return s, "", ""
	}
	colon := strings.IndexByte(s[start:start+at], ':')
	if colon < 0 {
		return s, "", ""
	}
	return s[:start+colon+1], s[start+colon+1 : start+at], s[start+at:]
}
