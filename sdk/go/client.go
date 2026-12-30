package weir

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"

	"github.com/luminyra/weir/sdk/go/internal/transport"
)

// What Client's errors are, for errors.Is. None of them says that a request
// cost nothing.
var (
	// ErrNoRecord is a trace that weir has no request of, yet or at all. A
	// request that has just been made may still show up.
	ErrNoRecord = transport.ErrNoRecord
	// ErrInvalid is a question that was not asked, since the ID is no trace
	// ID. It never becomes one.
	ErrInvalid = transport.ErrInvalid
	// ErrArgument identifies an invalid parameter rejected before sending.
	ErrArgument = transport.ErrArgument
	// ErrToken is a token that the TokenSource did not have.
	ErrToken = transport.ErrToken
	// ErrUnauthenticated is a token that weir does not accept.
	ErrUnauthenticated = transport.ErrUnauthenticated
	// ErrForbidden is a credential without permission for this operation.
	ErrForbidden = transport.ErrForbidden
	// ErrUnavailable is a weir that did not answer in time or could not. Ask
	// again later.
	ErrUnavailable = transport.ErrUnavailable
	// ErrUnexpected is an answer that weir does not give, as when the URL is
	// that of something else, or of a weir without this API, or when weir
	// takes the question for a wrong one, as from a machine that is an admin.
	ErrUnexpected = transport.ErrUnexpected
)

// Error is a refusal by weir or by what stands before it.
type Error = transport.Error

// TokenSource supplies a bearer credential for one identity.
type TokenSource = transport.TokenSource

// ClientConfig configures Weir's URL, token source, HTTP client and timeout.
type ClientConfig = transport.ClientConfig

// Client asks weir about the linked app's costs and usage. It is safe for concurrent use.
type Client struct{ transport *transport.Client }

// New takes ward machine tokens with weir.usage.read alone. It sends
// nothing yet: see Client.Check.
func New(cfg ClientConfig) (*Client, error) {
	c, err := transport.New(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{c}, nil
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
	reply, err := c.transport.Call(ctx, http.MethodGet, "/weir/v1/app/costs/"+traceID, nil, http.StatusOK)
	if err != nil {
		return Costs{}, err
	}
	return decodeCosts(reply.Body, traceID)
}

// json sends a typed request and decodes a single JSON object. Do not
// include decoding errors in messages, as the response can contain a key.
func (c *Client) json(ctx context.Context, method, path string, in, out any) error {
	var data []byte
	if in != nil {
		var err error
		data, err = json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%w: cannot encode request", ErrArgument)
		}
	}
	status := http.StatusOK
	if method == http.MethodPost {
		status = http.StatusCreated
	}
	reply, err := c.transport.Call(ctx, method, path, data, status)
	if err != nil {
		return err
	}
	body := bytes.TrimSpace(reply.Body)
	if len(body) == 0 || body[0] != '{' || json.Unmarshal(body, out) != nil {
		return fmt.Errorf("%w: invalid JSON response", ErrUnexpected)
	}
	return nil
}
