package upstream

import (
	"errors"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain"
)

func TestProxyObserve(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * 30 * time.Second) }
	var p Proxy
	if p.State() != ProxyUnknown {
		t.Fatalf("untested state %q", p.State())
	}
	steps := []struct {
		ok    bool
		moved string
		state string
	}{
		{true, "", ProxyUp},
		{false, "", ProxyUp}, // one lost test is not enough
		{true, "", ProxyUp},  // and a success forgets it
		{false, "", ProxyUp},
		{false, ProxyDown, ProxyDown},
		{false, "", ProxyDown}, // stays down without moving again
		{true, ProxyUp, ProxyUp},
		{true, "", ProxyUp},
	}
	for i, s := range steps {
		c := ProxyCheck{At: at(i), OK: s.ok}
		if !s.ok {
			c.Error = "connection refused"
		}
		if moved := p.Observe(c).To; moved != s.moved || p.State() != s.state {
			t.Fatalf("step %d: moved %q state %q, want %q %q", i, moved, p.State(), s.moved, s.state)
		}
		if p.Check == nil || !p.Check.At.Equal(at(i)) {
			t.Fatalf("step %d: check not recorded", i)
		}
	}
	// It went down at the second failure in a row.
	p = Proxy{}
	p.Observe(ProxyCheck{At: at(0)})
	p.Observe(ProxyCheck{At: at(1)})
	if p.DownSince == nil || !p.DownSince.Equal(at(1)) || p.Failures != 2 {
		t.Fatalf("down since %v after %d failures", p.DownSince, p.Failures)
	}
	if m := p.Observe(ProxyCheck{At: at(2), OK: true}); m.To != ProxyUp || !m.Since.Equal(at(1)) {
		t.Fatalf("came back %+v", m)
	}
	p.Observe(ProxyCheck{At: at(3)})
	p.Observe(ProxyCheck{At: at(4)})
	p.ResetHealth()
	if p.State() != ProxyUnknown || p.Failures != 0 {
		t.Fatalf("reset left %q, %d failures", p.State(), p.Failures)
	}
}

func TestMaskProxy(t *testing.T) {
	for in, want := range map[string]string{
		"":                                "",
		"http://proxy:3128":               "http://proxy:3128",
		"http://user@proxy:3128":          "http://user@proxy:3128",
		"socks5://user:p%40ss@proxy:1080": "socks5://user:***@proxy:1080",
		"http://user:a@b:c@proxy:3128/":   "http://user:***@proxy:3128/",
		"http://:secret@[::1]:3128":       "http://:***@[::1]:3128",
	} {
		masked := MaskProxy(in)
		if masked != want {
			t.Errorf("%q: masked %q, want %q", in, masked, want)
		}
		if got, err := UnmaskProxy(masked, in); err != nil || got != in {
			t.Errorf("%q: came back as %q %v", in, got, err)
		}
	}
	const stored = "socks5://user:secret@proxy:1080"
	for _, s := range []string{"", "http://other:1", "socks5://user:new@proxy:1080", "socks5://proxy:1080"} {
		if got, err := UnmaskProxy(s, stored); err != nil || got != s {
			t.Errorf("%q: %q %v", s, got, err)
		}
	}
	// The password goes to nowhere and nobody else.
	for _, s := range []string{"socks5://user:***@evil:1080", "socks5://admin:***@proxy:1080", "http://user:***@proxy:1080", "socks5://user:***@proxy:1081"} {
		if got, err := UnmaskProxy(s, stored); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%q: %q %v", s, got, err)
		}
	}
	if _, err := UnmaskProxy("http://user:***@proxy:1", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("nothing stored: %v", err)
	}
}
