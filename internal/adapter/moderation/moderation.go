// Package moderation asks a moderation endpoint in the format of OpenAI's
// Moderations API whether texts are harmful.
package moderation

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxInput and maxInputs bound one call: longer texts are split and
	// more texts sent in further calls.
	maxInput  = 16 << 10
	maxInputs = 32
	// maxAnswer bounds an answer.
	maxAnswer = 4 << 20
)

// Config says where the endpoint is.
type Config struct {
	// URL is the endpoint's whole URL.
	URL string
	// Key is sent as a bearer token, unless empty.
	Key string
	// Model is the moderation model; empty leaves it to the endpoint.
	Model string
	// Timeout bounds all the calls about one request.
	Timeout time.Duration
	// Transport is the client's; nil is http.DefaultTransport.
	Transport http.RoundTripper
}

// Client calls a moderation endpoint. It is safe for concurrent use.
type Client struct {
	cfg Config
	hc  *http.Client
}

// New returns a client.
func New(cfg Config) *Client {
	return &Client{cfg: cfg, hc: &http.Client{Transport: cfg.Transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // never take the key and the texts elsewhere
	}}}
}

// Moderate returns the categories under which the endpoint flags any of
// texts, sorted; none when it flags nothing. Its errors never hold the
// texts or the endpoint's answer.
func (c *Client) Moderate(ctx context.Context, texts []string) ([]string, error) {
	if c.cfg.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.cfg.Timeout)
		defer cancel()
	}
	var categories []string
	for batch := range slices.Chunk(split(texts), maxInputs) {
		flagged, err := c.call(ctx, batch)
		if err != nil {
			return nil, err
		}
		categories = append(categories, flagged...)
	}
	slices.Sort(categories)
	return slices.Compact(categories), nil
}

// split cuts long texts at character boundaries. Bytes that are no UTF-8,
// which a form may hold and JSON may not, become replacement characters.
func split(texts []string) []string {
	var out []string
	for _, t := range texts {
		t = strings.ToValidUTF8(t, "\uFFFD")
		for len(t) > maxInput {
			cut := maxInput
			for !utf8.RuneStart(t[cut]) {
				cut--
			}
			out = append(out, t[:cut])
			t = t[cut:]
		}
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (c *Client) call(ctx context.Context, input []string) ([]string, error) {
	body, err := json.Marshal(struct {
		Model string   `json:"model,omitempty"`
		Input []string `json:"input"`
	}{c.cfg.Model, input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.cfg.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Key)
	}
	res, err := c.hc.Do(req)
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err // without the URL, whose query may hold a key
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the moderation endpoint answered %d", res.StatusCode)
	}
	if len(data) > maxAnswer {
		return nil, errors.New("the moderation endpoint's answer is too large")
	}
	var answer struct {
		Results []struct {
			Flagged    *bool           `json:"flagged"`
			Categories map[string]bool `json:"categories"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, errors.New("the moderation endpoint's answer is not in the Moderations API's format")
	}
	if len(answer.Results) != len(input) {
		return nil, fmt.Errorf("the moderation endpoint judged %d of %d texts", len(answer.Results), len(input))
	}
	var categories []string
	for _, r := range answer.Results {
		if r.Flagged == nil {
			return nil, errors.New("the moderation endpoint's answer has a result without a verdict")
		}
		if !*r.Flagged {
			continue
		}
		n := len(categories)
		for name, on := range r.Categories {
			if on {
				categories = append(categories, name)
			}
		}
		if len(categories) == n {
			categories = append(categories, "flagged")
		}
	}
	return categories, nil
}
