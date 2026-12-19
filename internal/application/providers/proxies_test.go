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
	"testing"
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

func (w *world) SetProxyCheck(_ context.Context, id uuid.UUID, c upstream.ProxyCheck) error {
	p := w.proxies[id]
	p.Check = &c
	w.proxies[id] = p
	return nil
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
