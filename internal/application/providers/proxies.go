package providers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// ProxyTrace is where a proxy test asks who it is: Cloudflare's trace,
// which answers in plain text with the caller's address and country.
const ProxyTrace = "https://www.cloudflare.com/cdn-cgi/trace"

// ProxyView is a proxy as the API shows it: without its password, with
// the providers that use it.
type ProxyView struct {
	upstream.Proxy
	HasPassword bool `json:"has_password"`
	// State is up, down or unknown, before the first test.
	State     string   `json:"state"`
	Providers []string `json:"providers"`
}

func (s *Service) proxyView(ctx context.Context, p upstream.Proxy) (ProxyView, error) {
	users, err := s.Repo.ProxyUsers(ctx, p.ID)
	if users == nil {
		users = []string{}
	}
	v := ProxyView{Proxy: p, HasPassword: p.Password != "", State: p.State(), Providers: users}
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
	p, err := s.commands().createProxy.Handle(ctx, CreateProxy{By: actor, Proxy: p})
	if err != nil {
		return ProxyView{}, err
	}
	return s.proxyView(ctx, p)
}

// UpdateProxy changes the proxy ref names. A password left out of the
// patch is kept; an empty one removes it. Every provider that uses the
// proxy sends through the changed one from the next reload.
func (s *Service) UpdateProxy(ctx context.Context, actor access.Actor, ref string, patch Patch) (ProxyView, error) {
	p, err := s.commands().updateProxy.Handle(ctx, UpdateProxy{By: actor, Ref: ref, Patch: patch})
	if err != nil {
		return ProxyView{}, err
	}
	return s.proxyView(ctx, p)
}

// DeleteProxy deletes the proxy ref names, which no provider may use.
func (s *Service) DeleteProxy(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().deleteProxy.Handle(ctx, DeleteProxy{By: actor, Ref: ref})
	return err
}

// TestProxy sends a request through the proxy ref names, records what it
// found and returns it: whether it got through, how long it took, and
// the exit address and country the far side saw. It counts like a
// background check: a success brings a down proxy back.
func (s *Service) TestProxy(ctx context.Context, ref string) (upstream.ProxyCheck, error) {
	p, err := s.proxy(ctx, ref)
	if err != nil {
		return upstream.ProxyCheck{}, err
	}
	c := s.probeProxy(ctx, p.Address(), manualProxyTimeout)
	if err := s.recordProxyCheck(ctx, p.ID, c); err != nil {
		return c, err
	}
	return c, nil
}

// The time a test of a proxy may take: one an admin asked for, and a
// background check, which runs often and should notice a dead proxy
// quickly.
const (
	manualProxyTimeout = 10 * time.Second
	ProxyCheckTimeout  = 5 * time.Second
)

// proxyCheckers is how many proxies a round tests at once.
const proxyCheckers = 4

// CheckProxies tests every pool proxy, a few at a time, records what each
// test found, and moves a proxy down after [upstream.ProxyDownAfter]
// failures in a row or up after a success: while a proxy is down its
// providers take no requests. Each move alerts once and makes every
// instance reload. It returns how many proxies moved.
func (s *Service) CheckProxies(ctx context.Context) (int, error) {
	list, err := s.Repo.Proxies(ctx)
	if err != nil {
		return 0, err
	}
	var (
		mu    sync.Mutex
		moved int
		errs  []error
		wg    sync.WaitGroup
		slots = make(chan struct{}, proxyCheckers)
	)
	for _, p := range list {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			c := s.probeProxy(ctx, p.Address(), ProxyCheckTimeout)
			if ctx.Err() != nil {
				return // a test cut short by shutdown says nothing of the proxy
			}
			_, m, err := s.Repo.RecordProxyCheck(ctx, p.ID, c)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if !errors.Is(err, domain.ErrNotFound) { // deleted meanwhile
					errs = append(errs, fmt.Errorf("proxy %s: %w", p.Name, err))
				}
				return
			}
			if m.To != "" {
				moved++
				s.proxyMoved(ctx, p, c, m)
			}
		})
	}
	wg.Wait()
	if moved > 0 {
		errs = append(errs, s.Changes.Spread(ctx))
	}
	return moved, errors.Join(errs...)
}

// recordProxyCheck records a test of a proxy, and when it moved the
// proxy, alerts and makes every instance reload.
func (s *Service) recordProxyCheck(ctx context.Context, id uuid.UUID, c upstream.ProxyCheck) error {
	p, m, err := s.Repo.RecordProxyCheck(ctx, id, c)
	if err != nil || m.To == "" {
		return err
	}
	s.proxyMoved(ctx, p, c, m)
	return s.Changes.Spread(ctx)
}

// proxyMoved alerts that a proxy went down or came back, naming the
// providers it takes out or brings back.
func (s *Service) proxyMoved(ctx context.Context, p upstream.Proxy, c upstream.ProxyCheck, m upstream.ProxyMove) {
	users, err := s.Repo.ProxyUsers(ctx, p.ID)
	if err != nil {
		users = nil
	}
	if users == nil {
		users = []string{}
	}
	if m.To == upstream.ProxyDown {
		s.emit(ctx, alert.ProxyDownEvent(p.ID.String(), p.Name, c.Error, users, m.Since))
	} else {
		s.emit(ctx, alert.ProxyRecoveredEvent(p.ID.String(), p.Name, users, m.Since))
	}
}

// TestProxyURL tests a proxy that is not saved yet, such as one being
// typed into a form.
func (s *Service) TestProxyURL(ctx context.Context, p upstream.Proxy) (upstream.ProxyCheck, error) {
	if err := p.Validate(); err != nil {
		return upstream.ProxyCheck{}, err
	}
	return s.probeProxy(ctx, p.Address(), manualProxyTimeout), nil
}

func (s *Service) probeProxy(ctx context.Context, address string, timeout time.Duration) upstream.ProxyCheck {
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
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	trace := s.ProxyTrace
	if trace == "" {
		trace = ProxyTrace
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, trace, nil)
	if err != nil {
		c.Error = "invalid test page URL: " + err.Error()
		return c
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		c.Error = proxyError(err, timeout)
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
	// A page longer than what is read still came through the proxy; a
	// connection that broke while it did not.
	if err := sc.Err(); err != nil {
		if _, tooLong := errors.AsType[*http.MaxBytesError](err); !tooLong {
			c.Error = proxyError(err, timeout)
			return c
		}
	}
	c.OK = true
	return c
}

// userinfo matches the credentials in a URL.
var userinfo = regexp.MustCompile(`//[^/@\s]+@`)

// proxyError says briefly why a request through a proxy failed, without
// the proxy's credentials, which an error may quote.
func proxyError(err error, timeout time.Duration) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("timed out after %s", timeout)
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
