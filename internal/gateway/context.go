package gateway

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"fmt"
	"strings"
)

// blobTokens is what one base64 blob, such as an image, counts for in an
// estimate: about what providers charge for an image of a megapixel.
const blobTokens = 1600

// estimateTokens guesses a request's input tokens from its body: four
// bytes a token, except base64 data such as images and documents, which
// count blobTokens each instead of their size.
func estimateTokens(body []byte) int {
	d := jsontext.NewDecoder(bytes.NewReader(body))
	blobBytes, blobs := 0, 0
	for {
		tok, err := d.ReadToken()
		if err != nil {
			break
		}
		if tok.Kind() != '"' {
			continue
		}
		if s := tok.String(); isBlob(s) {
			blobBytes += len(s)
			blobs++
		}
	}
	return max((len(body)-blobBytes)/4+blobs*blobTokens, 1)
}

// isBlob reports a data URL, or a long string of base64, which unlike a
// long word mixes upper and lower case letters and digits.
func isBlob(s string) bool {
	if len(s) < 1024 {
		return false
	}
	if strings.HasPrefix(s, "data:") {
		return true
	}
	var upper, lower, digit bool
	for i := range len(s) {
		switch c := s[i]; {
		case 'A' <= c && c <= 'Z':
			upper = true
		case 'a' <= c && c <= 'z':
			lower = true
		case '0' <= c && c <= '9':
			digit = true
		case c == '+' || c == '/' || c == '=' || c == '-' || c == '_':
		default:
			return false
		}
	}
	return upper && lower && digit
}

// limits sets each candidate's context window and output limit: the
// admin's model settings, then the synced catalog; zero is unknown.
func (g *Gateway) limits(st *State, cands []candidate) {
	for i := range cands {
		c := &cands[i]
		m := st.models[strings.ToLower(c.target.Model)]
		c.window, c.output = m.ContextWindow, m.MaxOutputTokens
		if (c.window == 0 || c.output == 0) && g.o.Catalog != nil {
			if info, ok := g.o.Catalog.Lookup(c.target.Model); ok {
				c.window = cmp.Or(c.window, info.Context)
				c.output = cmp.Or(c.output, info.Output)
			}
		}
	}
}

// fits reports whether a request of input tokens that may write output
// tokens fits a context window: it does not when they reach 95% of it,
// which leaves room for the estimate's error. An unknown window fits.
func fits(window, input, output int) bool {
	return window == 0 || input+output < window*95/100
}

// fitting returns the candidates whose context window the request fits,
// and the largest window when none does.
func fitting(cands []candidate, input, output int) ([]candidate, int) {
	out := make([]candidate, 0, len(cands))
	largest := 0
	for _, c := range cands {
		if fits(c.window, input, output) {
			out = append(out, c)
		}
		largest = max(largest, c.window)
	}
	return out, largest
}

// maxTokens is the output limit to ask a candidate for: the request's own,
// or else the model's known output limit, capped at MaxOutputTokens and
// at the room the input leaves in the context window, or else
// DefaultMaxTokens. Only upstreams that require a limit use it.
func (g *Gateway) maxTokens(c candidate, requested, input int) int {
	if requested > 0 {
		return requested
	}
	out := g.o.DefaultMaxTokens
	if c.output > 0 {
		out = min(c.output, g.o.MaxOutputTokens)
	}
	if c.window > 0 {
		if room := c.window*95/100 - input; room < out {
			out = max(room, 1)
		}
	}
	return out
}

// tooLong reports an upstream's refusal of a request longer than the
// model's context window.
func tooLong(status int, msg string) bool {
	if status != 400 && status != 413 {
		return false
	}
	msg = strings.ToLower(msg)
	for _, p := range []string{"prompt is too long", "input is too long", "context length", "context_length_exceeded",
		"context window", "exceed context limit", "maximum context length"} {
		if strings.Contains(msg, p) {
			return true
		}
	}
	return false
}

// larger returns the candidates not yet tried whose known context window
// is larger than limit, if one of them is available now.
func (h *health) larger(cands []candidate, tried map[string]bool, limit int) []candidate {
	var out []candidate
	available := false
	for _, c := range cands {
		if c.window > limit && !tried[c.id()] {
			out = append(out, c)
			if ok, _, _ := h.available(c); ok {
				available = true
			}
		}
	}
	if !available {
		return nil
	}
	return out
}

func contextMessage(model string, input, output, window int) string {
	msg := fmt.Sprintf("this request needs about %d input tokens", input)
	if output > 0 {
		msg += fmt.Sprintf(" and %d output tokens", output)
	}
	return msg + fmt.Sprintf(", which exceeds the context window of model %s (%d tokens)", strconvQuote(model), window)
}
