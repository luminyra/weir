package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"strings"

	"github.com/luminyra/weir/internal/application/inference"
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

// maxTokens is the output limit to ask a inference.Candidate for; see
// [inference.MaxTokens].
func (g *Gateway) maxTokens(c inference.Candidate, requested, input int) int {
	return inference.MaxTokens(c, requested, input, g.o.DefaultMaxTokens, g.o.MaxOutputTokens)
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

func contextMessage(model string, input, output, window int) string {
	msg := fmt.Sprintf("this request needs about %d input tokens", input)
	if output > 0 {
		msg += fmt.Sprintf(" and %d output tokens", output)
	}
	return msg + fmt.Sprintf(", which exceeds the context window of model %s (%d tokens)", strconvQuote(model), window)
}
