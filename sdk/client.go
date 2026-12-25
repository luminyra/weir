package weir

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// What Client's errors are, for errors.Is. None of them says that a request
// cost nothing.
var (
	// ErrNoRecord is a trace that weir has no request of, yet or at all. A
	// request that has just been made may still show up.
	ErrNoRecord = errors.New("weir: no request of the trace is recorded")
	// ErrInvalid is a question that was not asked, since the ID is no trace
	// ID. It never becomes one.
	ErrInvalid = errors.New("weir: invalid trace ID")
	// ErrToken is a token that the TokenSource did not have.
	ErrToken = errors.New("weir: no access token")
	// ErrUnauthenticated is a token that weir does not accept.
	ErrUnauthenticated = errors.New("weir: the access token is not accepted")
	// ErrForbidden is a token without the role weir.usage.read, or of a ward
	// app that no application in weir is linked to. Its text says which.
	ErrForbidden = errors.New("weir: not allowed")
	// ErrUnavailable is a weir that did not answer in time or could not. Ask
	// again later.
	ErrUnavailable = errors.New("weir: unavailable")
	// ErrUnexpected is an answer that weir does not give, as when the URL is
	// that of something else, or of a weir without this API, or when weir
	// takes the question for a wrong one, as from a machine that is an admin.
	ErrUnexpected = errors.New("weir: unexpected answer")
)

// Error is a refusal by weir, or by what stands before it. It unwraps to one
// of the errors above.
type Error struct {
	// Status is the HTTP status.
	Status int
	// Code, Reason and Message are weir's, such as PERMISSION_DENIED, and
	// empty when the answer was not in weir's form. Each is cut to 1 KiB.
	Code, Reason, Message string

	kind  error
	after time.Duration // of Retry-After
}

func (e *Error) Error() string {
	s := fmt.Sprintf("%v: HTTP %d", e.kind, e.Status)
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Unwrap returns what the refusal is, such as ErrForbidden.
func (e *Error) Unwrap() error { return e.kind }

// TokenSource supplies ward access tokens. The MachineTokens of ward/sdk
// are one: a machine of the app's with the role weir.usage.read alone.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// ClientConfig says how a backend reaches weir. Its tags let
// github.com/luminyra/conf and TOML decoders fill it. Tokens is set in code.
type ClientConfig struct {
	// URL is weir's, without a path: https://models.example.com.
	URL string `toml:"url" json:"url" env:"URL" required:"true" usage:"weir's URL, such as https://models.example.com"`
	// Insecure allows an http URL, inside a private network only: the token
	// is sent in the clear.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE" usage:"allow an http URL, inside a private network only"`
	// Timeout bounds a call of Client's, the token and three tries included.
	// The default, 8 seconds, is less than till/sdk/usage gives a step.
	Timeout time.Duration `toml:"timeout" json:"timeout,format:units" env:"TIMEOUT" usage:"how long a question may take, tries included; default 8s"`
	// Tokens are the app's own, required.
	Tokens TokenSource `toml:"-" json:"-"`
	// HTTP sends the requests. Nil is a client with http.DefaultTransport.
	// Redirects are not followed in any case.
	HTTP *http.Client `toml:"-" json:"-"`
}

// Client asks weir what the app's requests cost. It is safe for concurrent
// use.
type Client struct {
	base    string
	tokens  TokenSource
	http    http.Client
	timeout time.Duration
}

const (
	defaultTimeout = 8 * time.Second
	// tries is how often a question is asked when weir is unavailable, and
	// pause is about how long after the first; it doubles.
	tries = 3
	pause = 100 * time.Millisecond
	// maxAnswer is far more than the 100 requests that weir lists take.
	maxAnswer = 4 << 20
)

// New returns a client of the weir that cfg names. It sends nothing yet: see
// Client.Check.
func New(cfg ClientConfig) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	switch {
	case err != nil:
		// The error quotes the URL, which may have a password.
		return nil, errors.New("weir: URL cannot be read")
	case u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return nil, errors.New("weir: URL must be like https://models.example.com")
	case u.Scheme == "http" && !cfg.Insecure:
		return nil, errors.New("weir: an http URL needs Insecure, since the token is sent in the clear")
	case cfg.Tokens == nil:
		return nil, errors.New("weir: Tokens are required")
	case cfg.Timeout < 0:
		return nil, errors.New("weir: Timeout is negative")
	}
	c := &Client{base: strings.TrimRight(u.String(), "/"), tokens: cfg.Tokens, timeout: cfg.Timeout}
	if c.timeout == 0 {
		c.timeout = defaultTimeout
	}
	if cfg.HTTP != nil {
		c.http = *cfg.HTTP
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

// Check returns nil when weir answers the app's questions for costs. Call it at startup:
// ErrForbidden, ErrUnauthenticated and ErrUnexpected mean that nobody can be
// charged until the deployment is put right, while ErrUnavailable and
// ErrToken may pass.
//
// It asks for a trace that nobody used, so it cannot tell whether the calls
// are found: not when their weir key is of another application than the one
// linked to the token's ward app, nor when the application lacks
// durable_usage. For that, make a call and read its costs.
func (c *Client) Check(ctx context.Context) error {
	_, err := c.Costs(ctx, random(16))
	if errors.Is(err, ErrNoRecord) {
		return nil
	}
	return err
}

// Costs returns what the requests of a trace, by Trace.ID, have cost so far.
// Look at Settled before Cost. It fails with ErrNoRecord when weir knows of
// none, and with another error of this package when the cost could not be
// found out. A weir that is unavailable is asked three times.
func (c *Client) Costs(ctx context.Context, traceID string) (Costs, error) {
	if !validTrace(traceID) {
		return Costs{}, fmt.Errorf("%w: %q is not 32 lowercase hex digits", ErrInvalid, traceID)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return Costs{}, fmt.Errorf("%w: %w", ErrToken, err)
	}
	if token == "" {
		return Costs{}, fmt.Errorf("%w: it is empty", ErrToken)
	}
	for n := 1; ; n++ {
		costs, err := c.ask(ctx, traceID, token)
		if n == tries || !errors.Is(err, ErrUnavailable) || !wait(ctx, n, err) {
			return costs, err
		}
	}
}

// wait waits before the next try after the nth, and reports whether there is
// time for one.
func wait(ctx context.Context, n int, err error) bool {
	d := pause << (n - 1)
	d += rand.N(d / 2)
	if e, ok := errors.AsType[*Error](err); ok {
		d = max(d, e.after)
	}
	if end, ok := ctx.Deadline(); ok && time.Until(end) <= d {
		return false
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (c *Client) ask(ctx context.Context, traceID, token string) (Costs, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout/tries)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/weir/v1/app/costs/"+traceID, nil)
	if err != nil {
		return Costs{}, fmt.Errorf("%w: %w", ErrUnexpected, err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(r)
	if err != nil {
		return Costs{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if resp.StatusCode != http.StatusOK {
		return Costs{}, refusal(resp, body)
	}
	if err != nil {
		return Costs{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if len(body) > maxAnswer {
		return Costs{}, fmt.Errorf("%w: over %d bytes", ErrUnexpected, maxAnswer)
	}
	return decodeCosts(body, traceID)
}

// cut keeps a log line, or a store's, from taking whatever answers for weir.
func cut(s string) string {
	const most = 1 << 10
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most], "") + "…"
}

// noRecord is weir's reason for a trace without requests. A 404 without it
// comes from something else, and says nothing of the trace.
const noRecord = "WEIR_TRACE_NOT_FOUND"

// refusal makes an Error of an answer that is no success.
func refusal(resp *http.Response, body []byte) error {
	e := &Error{Status: resp.StatusCode}
	var problem struct {
		Code    string `json:"code"`
		Detail  string `json:"detail"`
		Details []struct {
			Reason string `json:"reason"`
		} `json:"details"`
	}
	if json.Unmarshal(body, &problem) == nil {
		e.Code, e.Message = cut(problem.Code), cut(problem.Detail)
		for _, d := range problem.Details {
			if d.Reason != "" {
				e.Reason = cut(d.Reason)
			}
		}
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		e.after = time.Duration(min(s, 3600)) * time.Second
	}
	switch s := resp.StatusCode; {
	case s == http.StatusNotFound && e.Reason == noRecord:
		e.kind = ErrNoRecord
	case s == http.StatusUnauthorized:
		e.kind = ErrUnauthenticated
	case s == http.StatusForbidden:
		e.kind = ErrForbidden
	case s == http.StatusRequestTimeout, s == http.StatusTooManyRequests, s >= 500:
		e.kind = ErrUnavailable
	default:
		e.kind = ErrUnexpected
	}
	return e
}
