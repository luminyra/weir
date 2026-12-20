package weir

import (
	"net/http"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/config"
)

func TestProxyConnectionHealth(t *testing.T) {
	c := newClients(config.Gateway{}, nil)
	for _, proxy := range []string{"", "http://127.0.0.1:7890"} {
		hc, err := c.get(proxy)
		if err != nil {
			t.Fatal(err)
		}
		tr := hc.Transport.(*http.Transport)
		if proxy == "" {
			if tr.HTTP2 != nil {
				t.Fatal("unexpected ping policy for default transport")
			}
			continue
		}
		h := tr.HTTP2
		if !tr.ForceAttemptHTTP2 || h == nil || h.SendPingTimeout <= 0 || h.PingTimeout <= 0 || h.SendPingTimeout+h.PingTimeout > 30*time.Second {
			t.Fatal("stalled proxy tunnels must be detected within 30 seconds")
		}
	}
}
