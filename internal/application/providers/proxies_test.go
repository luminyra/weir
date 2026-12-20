package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func (w *world) Proxies(context.Context) ([]upstream.Proxy, error) {
	var out []upstream.Proxy
	for _, p := range w.proxies {
		out = append(out, p)
	}
	return out, nil
}

func (w *world) Proxy(_ context.Context, id uuid.UUID) (upstream.Proxy, error) {
	if p, ok := w.proxies[id]; ok {
		return p, nil
	}
	return upstream.Proxy{}, domain.ErrNotFound
}

func (w *world) CreateProxy(_ context.Context, p *upstream.Proxy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.ID = uuid.NewV7()
	w.proxies[p.ID] = *p
	return nil
}

func (w *world) UpdateProxy(_ context.Context, p *upstream.Proxy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	w.proxies[p.ID] = *p
	return nil
}

func (w *world) DeleteProxy(ctx context.Context, id uuid.UUID) error {
	if users, _ := w.ProxyUsers(ctx, id); len(users) > 0 {
		return domain.Violation("in use")
	}
	delete(w.proxies, id)
	return nil
}

func (w *world) RecordProxyCheck(_ context.Context, id uuid.UUID, c upstream.ProxyCheck) (upstream.Proxy, upstream.ProxyMove, error) {
	w.proxyMu.Lock()
	defer w.proxyMu.Unlock()
	p, ok := w.proxies[id]
	if !ok {
		return p, upstream.ProxyMove{}, domain.ErrNotFound
	}
	m := p.Observe(c)
	w.proxies[id] = p
	return p, m, nil
}

func (w *world) ProxyUsers(_ context.Context, id uuid.UUID) ([]string, error) {
	var names []string
	for _, p := range w.providers {
		if p.ProxyID != nil && *p.ProxyID == id {
			names = append(names, p.Name)
		}
	}
	return names, nil
}

func parseProxyAuth(h string) (user, pass string, ok bool) {
	r := http.Request{Header: http.Header{"Authorization": {h}}}
	return r.BasicAuth()
}

func TestProxies(t *testing.T) {
	// A forward proxy that wants a password, and the page a test asks.
	trace := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "fl=1\nip=203.0.113.7\nloc=JP\n")
	}))
	defer trace.Close()
	forward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := parseProxyAuth(r.Header.Get("Proxy-Authorization")); !ok || user != "u" || pass != "secret" {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		res, err := http.Get(r.URL.String())
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		io.Copy(w, res.Body)
	}))
	defer forward.Close()

	s, w := newService()
	s.ProxyTrace = trace.URL
	s.Clients = func(proxy string) (*http.Client, error) {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}}, nil
	}
	ctx, root := t.Context(), access.Actor{Admin: true}

	if _, err := s.CreateProxy(ctx, root, upstream.Proxy{Name: "bad", URL: "ftp://x:1"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("bad scheme: %v", err)
	}
	if _, err := s.CreateProxy(ctx, root, upstream.Proxy{Name: "inline", URL: "http://u:p@x:1"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("credentials in url: %v", err)
	}
	v, err := s.CreateProxy(ctx, root, upstream.Proxy{Name: "tokyo", URL: forward.URL, Username: "u", Password: "wrong"})
	if err != nil || v.Password != "" || !v.HasPassword {
		t.Fatalf("create: %+v %v", v, err)
	}

	c, err := s.TestProxy(ctx, "Tokyo")
	if err != nil || c.OK || !strings.Contains(c.Error, "407") {
		t.Fatalf("wrong password: %+v %v", c, err)
	}
	if strings.Contains(c.Error, "wrong") {
		t.Fatal("error shows the password")
	}
	if _, err := s.UpdateProxy(ctx, root, "tokyo", patch(`{"password":"secret"}`)); err != nil {
		t.Fatal(err)
	}
	if w.proxies[v.ID].Username != "u" || w.proxies[v.ID].Check != nil {
		t.Fatal("update lost the username or kept a stale check")
	}
	c, err = s.TestProxy(ctx, v.ID.String())
	if err != nil || !c.OK || c.IP != "203.0.113.7" || c.Country != "JP" {
		t.Fatalf("test: %+v %v", c, err)
	}
	if w.proxies[v.ID].Check == nil || !w.proxies[v.ID].Check.OK {
		t.Fatal("check not recorded")
	}
	if c, _ := s.TestProxyURL(ctx, upstream.Proxy{Name: "x", URL: forward.URL, Username: "u", Password: "secret"}); !c.OK {
		t.Fatalf("unsaved: %+v", c)
	}

	// A provider uses it by ID; the runtime sees its address.
	p, err := s.Create(ctx, root, upstream.Provider{Name: "oai", Preset: "openai", ProxyID: &v.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.providers[p.ID].ProxyAddress; !strings.Contains(got, "u:secret@") {
		t.Fatalf("address %q", got)
	}
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "x", Preset: "openai", ProxyID: new(uuid.NewV7())}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("unknown proxy: %v", err)
	}
	list, _ := s.Proxies(ctx)
	if len(list) != 1 || !slices.Equal(list[0].Providers, []string{"oai"}) {
		t.Fatalf("users: %+v", list)
	}
	if err := s.DeleteProxy(ctx, root, "tokyo"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("delete in use: %v", err)
	}

	// Setting the provider's own URL leaves the pool.
	if _, err := s.Update(ctx, root, "oai", patch(`{"proxy":"socks5://127.0.0.1:1080"}`)); err != nil {
		t.Fatal(err)
	}
	if got := w.providers[p.ID]; got.ProxyID != nil || got.Proxy == "" {
		t.Fatalf("provider: %+v", got)
	}
	if err := s.DeleteProxy(ctx, root, "tokyo"); err != nil {
		t.Fatal(err)
	}
}

func TestCheckProxies(t *testing.T) {
	trace := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "ip=203.0.113.7\nloc=JP\n")
	}))
	defer trace.Close()
	var dead atomic.Bool
	forward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dead.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		res, err := http.Get(r.URL.String())
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		io.Copy(w, res.Body)
	}))
	defer forward.Close()

	s, w := newService()
	s.ProxyTrace = trace.URL
	s.Clients = func(proxy string) (*http.Client, error) {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}}, nil
	}
	ctx, root := t.Context(), access.Actor{Admin: true}
	px, err := s.CreateProxy(ctx, root, upstream.Proxy{Name: "tokyo", URL: forward.URL})
	if err != nil {
		t.Fatal(err)
	}
	if px.State != upstream.ProxyUnknown {
		t.Fatalf("new proxy is %q", px.State)
	}
	if _, err := s.Create(ctx, root, upstream.Provider{Name: "oai", Preset: "openai", ProxyID: &px.ID}); err != nil {
		t.Fatal(err)
	}
	// Another proxy, which nobody uses and never answers.
	if _, err := s.CreateProxy(ctx, root, upstream.Proxy{Name: "nowhere", URL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	round := func(wantMoved int) {
		t.Helper()
		if n, err := s.CheckProxies(ctx); err != nil || n != wantMoved {
			t.Fatalf("moved %d (%v), want %d", n, err, wantMoved)
		}
	}
	state := func(name string) string {
		t.Helper()
		v, err := s.GetProxy(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return v.State
	}
	w.events, w.spread = nil, 0
	round(0)
	// One failure is not enough: nowhere stays up until the next.
	if state("tokyo") != upstream.ProxyUp || state("nowhere") != upstream.ProxyUp {
		t.Fatalf("after one round: %s, %s", state("tokyo"), state("nowhere"))
	}
	round(1) // the second failure takes nowhere down
	if state("nowhere") != upstream.ProxyDown || !slices.Equal(w.events, []string{"proxy.down"}) || w.spread != 1 {
		t.Fatalf("nowhere %s, events %v, spread %d", state("nowhere"), w.events, w.spread)
	}

	dead.Store(true)
	round(0)
	if state("tokyo") != upstream.ProxyUp {
		t.Fatal("one failure took tokyo down")
	}
	round(1)
	v, _ := s.GetProxy(ctx, "tokyo")
	if v.State != upstream.ProxyDown || v.DownSince == nil || v.Check == nil || !strings.Contains(v.Check.Error, "502") {
		t.Fatalf("tokyo after two failures: %+v", v)
	}
	if !slices.Equal(w.events, []string{"proxy.down", "proxy.down"}) || w.spread != 2 {
		t.Fatalf("events %v, spread %d", w.events, w.spread)
	}
	round(0) // still down: no second alert
	if len(w.events) != 2 {
		t.Fatalf("events %v", w.events)
	}

	// A test an admin asks for counts: one success brings it back.
	dead.Store(false)
	if c, err := s.TestProxy(ctx, "tokyo"); err != nil || !c.OK {
		t.Fatalf("test: %+v %v", c, err)
	}
	if state("tokyo") != upstream.ProxyUp || w.events[2] != "proxy.recovered" || w.spread != 3 {
		t.Fatalf("tokyo %s, events %v, spread %d", state("tokyo"), w.events, w.spread)
	}

	// Changing its address forgets its state.
	dead.Store(true)
	round(0)
	round(1)
	if _, err := s.UpdateProxy(ctx, root, "tokyo", patch(`{"url":"http://127.0.0.1:2","down_since":null,"failures":0}`)); err != nil {
		t.Fatal(err)
	}
	if state("tokyo") != upstream.ProxyUnknown {
		t.Fatalf("after a new address: %s", state("tokyo"))
	}
	// A patch cannot set the state.
	if _, err := s.UpdateProxy(ctx, root, "nowhere", patch(`{"down_since":null,"failures":0}`)); err != nil {
		t.Fatal(err)
	}
	if state("nowhere") != upstream.ProxyDown {
		t.Fatal("a patch brought nowhere up")
	}
}

func TestProbeProxyFailures(t *testing.T) {
	s, _ := newService()
	s.Clients = func(string) (*http.Client, error) { return http.DefaultClient, nil }
	// A body cut short is a broken connection, not a working proxy.
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "ip=192.0.2.1\n")
	}))
	defer cut.Close()
	s.ProxyTrace = cut.URL
	if c := s.probeProxy(t.Context(), "http://proxy.invalid", time.Second); c.OK || c.Error == "" {
		t.Errorf("cut body: %+v", c)
	}
	// A long page still came through.
	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ip=192.0.2.1\n"+strings.Repeat("x=y\n", 2000))
	}))
	defer long.Close()
	s.ProxyTrace = long.URL
	if c := s.probeProxy(t.Context(), "http://proxy.invalid", time.Second); !c.OK || c.IP != "192.0.2.1" {
		t.Errorf("long page: %+v", c)
	}
	// An invalid test page fails instead of panicking.
	s.ProxyTrace = "http://[::1"
	if c := s.probeProxy(t.Context(), "http://proxy.invalid", time.Second); c.OK || c.Error == "" {
		t.Errorf("bad URL: %+v", c)
	}
}
