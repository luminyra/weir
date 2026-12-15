package gateway

import (
	"net/http"
	"time"

	"github.com/luminyra/lane"
)

// resetAfter reads how long an upstream asks to wait after a rate limit,
// from Retry-After, Anthropic's anthropic-ratelimit-*-reset and OpenAI's
// x-ratelimit-reset-* headers. It prefers the resets of the limits that are
// exhausted. ok is false when no header says.
func resetAfter(h http.Header, now time.Time) (time.Duration, bool) {
	if d, ok := lane.RetryAfter(h, now); ok {
		return d, true
	}
	var exhausted, any time.Duration
	note := func(d time.Duration, out bool) {
		if d <= 0 {
			return
		}
		if out && (exhausted == 0 || d > exhausted) {
			exhausted = d
		}
		if any == 0 || d < any {
			any = d
		}
	}
	for _, kind := range []string{"requests", "tokens", "input-tokens", "output-tokens"} {
		if v := h.Get("Anthropic-Ratelimit-" + kind + "-Reset"); v != "" {
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				note(t.Sub(now), h.Get("Anthropic-Ratelimit-"+kind+"-Remaining") == "0")
			}
		}
		if v := h.Get("X-Ratelimit-Reset-" + kind); v != "" {
			if d, err := time.ParseDuration(v); err == nil {
				note(d, h.Get("X-Ratelimit-Remaining-"+kind) == "0")
			}
		}
	}
	switch {
	case exhausted > 0:
		return exhausted, true
	case any > 0:
		return any, true
	}
	return 0, false
}
