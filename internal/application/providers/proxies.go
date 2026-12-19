package providers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// ProxyTrace is where a proxy test asks who it is: Cloudflare's trace,
// which answers in plain text with the caller's address and country.
const ProxyTrace = "https://www.cloudflare.com/cdn-cgi/trace"

// ProxyView is a proxy as the API shows it: without its password, with
// the providers that use it.
type ProxyView struct {
	upstream.Proxy
	HasPassword bool     `json:"has_password"`
	Providers   []string `json:"providers"`
}

func (s *Service) proxyView(ctx context.Context, p upstream.Proxy) (ProxyView, error) {
	users, err := s.Repo.ProxyUsers(ctx, p.ID)
	if users == nil {
		users = []string{}
	}
	v := ProxyView{Proxy: p, HasPassword: p.Password != "", Providers: users}
	v.Password = ""
	return v, err
}

// checkProxy checks that the pool proxy a provider names exists.
func (s *Service) checkProxy(ctx context.Context, p *upstream.Provider) error {
	if p.ProxyID == nil {
		return nil
	}
	px, err := s.Repo.Proxy(ctx, *p.ProxyID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Invalid("proxy_id", "names no proxy")
	}
	p.ProxyAddress = px.Address()
	return err
}

// proxy returns a proxy by ID or name, with its password.
func (s *Service) proxy(ctx context.Context, ref string) (upstream.Proxy, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.Proxy(ctx, id)
	}
	list, err := s.Repo.Proxies(ctx)
	if err != nil {
		return upstream.Proxy{}, err
	}
	for _, p := range list {
		if strings.EqualFold(p.Name, ref) {
			return p, nil
		}
	}
	return upstream.Proxy{}, domain.ErrNotFound
}

// Proxies lists the proxies by name.
func (s *Service) Proxies(ctx context.Context) ([]ProxyView, error) {
	list, err := s.Repo.Proxies(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProxyView, 0, len(list))
	for _, p := range list {
		v, err := s.proxyView(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// GetProxy returns a proxy by ID or name.
func (s *Service) GetProxy(ctx context.Context, ref string) (ProxyView, error) {
	p, err := s.proxy(ctx, ref)
	if err != nil {
		return ProxyView{}, err
	}
	return s.proxyView(ctx, p)
}

// CreateProxy adds a proxy.
func (s *Service) CreateProxy(ctx context.Context, actor access.Actor, p upstream.Proxy) (ProxyView, error) {
	p.Check = nil
	if err := s.Repo.CreateProxy(ctx, &p); err != nil {
		return ProxyView{}, err
	}
	s.Changes.Record(ctx, actor, "create", "proxy", p.ID.String(), map[string]any{"name": p.Name, "url": p.URL})
	return s.proxyView(ctx, p)
}

// UpdateProxy changes the proxy ref names. A password left out of the
// patch is kept; an empty one removes it. Every provider that uses the
// proxy sends through the changed one from the next reload.
func (s *Service) UpdateProxy(ctx context.Context, actor access.Actor, ref string, patch Patch) (ProxyView, error) {
	p, err := s.proxy(ctx, ref)
	if err != nil {
		return ProxyView{}, err
	}
	present, err := patch.Fields()
	if err != nil {
		return ProxyView{}, err
	}
	id, created, check, oldURL, oldUser := p.ID, p.CreatedAt, p.Check, p.URL, p.Username
	if err := patch.Apply(&p); err != nil {
		return ProxyView{}, err
	}
	p.ID, p.CreatedAt, p.Check = id, created, check
	if p.URL != oldURL || p.Username != oldUser || present["password"] {
		p.Check = nil // a test of what it was says nothing of what it is
	}
	if err := s.Repo.UpdateProxy(ctx, &p); err != nil {
		return ProxyView{}, err
	}
	detail := map[string]any{"name": p.Name}
	for k := range present {
		detail["set_"+k] = true
	}
	s.Changes.Record(ctx, actor, "update", "proxy", p.ID.String(), detail)
	return s.proxyView(ctx, p)
}

// DeleteProxy deletes the proxy ref names, which no provider may use.
func (s *Service) DeleteProxy(ctx context.Context, actor access.Actor, ref string) error {
	p, err := s.proxy(ctx, ref)
	if err != nil {
		return err
	}
	if err := s.Repo.DeleteProxy(ctx, p.ID); err != nil {
		return err
	}
	s.Changes.Record(ctx, actor, "delete", "proxy", p.ID.String(), map[string]any{"name": p.Name})
	return nil
}

// TestProxy sends a request through the proxy ref names, records what it
// found and returns it: whether it got through, how long it took, and
// the exit address and country the far side saw.
func (s *Service) TestProxy(ctx context.Context, ref string) (upstream.ProxyCheck, error) {
	p, err := s.proxy(ctx, ref)
	if err != nil {
		return upstream.ProxyCheck{}, err
	}
	c := s.probeProxy(ctx, p.Address())
	if err := s.Repo.SetProxyCheck(ctx, p.ID, c); err != nil {
		return c, err
	}
	return c, nil
}

// TestProxyURL tests a proxy that is not saved yet, such as one being
// typed into a form.
func (s *Service) TestProxyURL(ctx context.Context, p upstream.Proxy) (upstream.ProxyCheck, error) {
	if err := p.Validate(); err != nil {
		return upstream.ProxyCheck{}, err
	}
	return s.probeProxy(ctx, p.Address()), nil
}

func (s *Service) probeProxy(ctx context.Context, address string) upstream.ProxyCheck {
	c := upstream.ProxyCheck{At: time.Now().UTC()}
	if s.Clients == nil {
		c.Error = "this weir cannot test proxies"
		return c
	}
	client, err := s.Clients(address)
	if err != nil {
		c.Error = err.Error()
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	trace := s.ProxyTrace
	if trace == "" {
		trace = ProxyTrace
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, trace, nil)
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		c.Error = proxyError(err)
		return c
	}
	defer res.Body.Close()
	c.LatencyMS = time.Since(start).Milliseconds()
	if res.StatusCode >= 400 {
		c.Error = fmt.Sprintf("the test page answered %s through the proxy", res.Status)
		return c
	}
	sc := bufio.NewScanner(http.MaxBytesReader(nil, res.Body, 4096))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "ip":
			c.IP = v
		case "loc":
			c.Country = v
		}
	}
	c.OK = true
	return c
}

// userinfo matches the credentials in a URL.
var userinfo = regexp.MustCompile(`//[^/@\s]+@`)

// proxyError says briefly why a request through a proxy failed, without
// the proxy's credentials, which an error may quote.
func proxyError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out after 10 s"
	case strings.Contains(err.Error(), "407"), strings.Contains(err.Error(), "Proxy Authentication Required"):
		return "the proxy refused the username or password (407)"
	}
	msg := err.Error()
	// "Get \"https://…\": proxyconnect tcp: …" says the URL weir asked
	// for, which is the same for every test: keep what went wrong.
	if i := strings.Index(msg, "\": "); i >= 0 {
		msg = msg[i+3:]
	}
	return userinfo.ReplaceAllString(msg, "//***@")
}
