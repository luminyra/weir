package weir

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/luminyra/obs/telemetry"

	"github.com/luminyra/weir/internal/config"
)

// clients makes one HTTP client per upstream proxy and reuses it, so that
// connections survive reloads.
type clients struct {
	cfg config.Gateway
	ins *telemetry.Instruments

	mu  sync.Mutex
	got map[string]*http.Client
}

func newClients(cfg config.Gateway, ins *telemetry.Instruments) *clients {
	return &clients{cfg: cfg, ins: ins, got: map[string]*http.Client{}}
}

// get returns the client for a proxy URL; empty uses the environment's
// proxy settings.
func (c *clients) get(proxy string) (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hc, ok := c.got[proxy]; ok {
		return hc, nil
	}
	t := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: c.cfg.DialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          1024,
		MaxIdleConnsPerHost:   c.cfg.MaxIdleConnsPerHost,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: c.cfg.ResponseHeaderTimeout,
		ExpectContinueTimeout: time.Second,
	}
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || u.Host == "" {
			return nil, errors.New("the proxy's address is not a URL") // which may hold its password
		}
		t.Proxy = http.ProxyURL(u)
		// A local proxy can keep TCP open after its upstream tunnel stalls.
		// Check the HTTP/2 peer so later requests don't reuse a dead tunnel.
		t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second}
	}
	var rt http.RoundTripper = t
	if c.ins != nil {
		rt = c.ins.HTTPTransport(t)
	}
	hc := &http.Client{Transport: rt}
	c.got[proxy] = hc
	return hc, nil
}
