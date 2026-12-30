// Package admin manages Weir from trusted backend processes. Supply a
// dedicated administrator credential, separate from application tokens.
package admin

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	weir "github.com/luminyra/weir/sdk/go"
	"github.com/luminyra/weir/sdk/go/internal/transport"
)

// Client is safe for concurrent use with a concurrent TokenSource.
type Client struct{ http *transport.Client }

// New configures an administrator client. Authorization is checked by
// Weir on each request. Use Status for a read-only connectivity check.
func New(cfg weir.ClientConfig) (*Client, error) {
	c, err := transport.New(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{c}, nil
}

// Nullable represents a patch field which accepts explicit JSON null.
// Its zero value omits the field. Set and Clear select the other states.
type Nullable[T any] struct {
	value   *T
	present bool
}

func Set[T any](v T) Nullable[T]                   { return Nullable[T]{&v, true} }
func Clear[T any]() Nullable[T]                    { return Nullable[T]{present: true} }
func (n Nullable[T]) IsZero() bool                 { return !n.present }
func (n Nullable[T]) MarshalJSON() ([]byte, error) { return json.Marshal(n.value) }

// PageQuery starts at the beginning when After is empty. Zero uses
// Weir's default limit. Reuse the same filters with the returned cursor.
type PageQuery struct {
	Limit int
	After string
}

type Page[T any] struct {
	Items []T
	Next  string
}

// Each reference is one path component, even model names containing '/'.
// Invalid paths stay empty through filtering and fail before token lookup.
func path(parts ...string) string {
	var b strings.Builder
	b.WriteString("/weir/v1/admin")
	for _, s := range parts {
		if s == "" || strings.TrimSpace(s) != s || s == "." || s == ".." || !utf8.ValidString(s) || strings.ContainsAny(s, "\r\n\x00\\") {
			return ""
		}
		b.WriteByte('/')
		b.WriteString(url.PathEscape(s))
	}
	return b.String()
}

func query(p string, q PageQuery, filters url.Values) string {
	if p == "" || q.Limit < 0 {
		return ""
	}
	if filters == nil {
		filters = url.Values{}
	}
	for key := range filters {
		if filters.Get(key) == "" {
			filters.Del(key)
		}
	}
	if q.Limit != 0 {
		filters.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.After != "" {
		filters.Set("after", q.After)
	}
	if len(filters) == 0 {
		return p
	}
	return p + "?" + filters.Encode()
}

func (c *Client) send(ctx context.Context, method, p string, in any, codes ...int) (transport.Reply, error) {
	if p == "" {
		return transport.Reply{}, fmt.Errorf("%w: invalid reference or limit", weir.ErrArgument)
	}
	var data []byte
	if in != nil {
		var err error
		data, err = json.Marshal(in)
		if err != nil {
			return transport.Reply{}, fmt.Errorf("%w: cannot encode request", weir.ErrArgument)
		}
	}
	reply, err := c.http.Call(ctx, method, p, data, codes...)
	// Problem details can quote invalid credentials or upstream replies.
	if problem, ok := errors.AsType[*weir.Error](err); ok {
		safe := *problem
		safe.Message = ""
		return transport.Reply{}, &safe
	}
	return reply, err
}

func request[T any](ctx context.Context, c *Client, method, p string, in any, codes ...int) (T, error) {
	var out T
	reply, err := c.send(ctx, method, p, in, codes...)
	if err != nil {
		return out, err
	}
	return decode[T](reply.Body)
}

func decode[T any](data []byte) (T, error) {
	var out T
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, &out) != nil {
		var zero T
		return zero, fmt.Errorf("%w: invalid management response", weir.ErrUnexpected)
	}
	return out, nil
}

func get[T any](ctx context.Context, c *Client, p string) (T, error) {
	return request[T](ctx, c, http.MethodGet, p, nil, http.StatusOK)
}

func (c *Client) remove(ctx context.Context, p string) error {
	_, err := c.send(ctx, http.MethodDelete, p, nil, http.StatusNoContent)
	return err
}

func page[T any](ctx context.Context, c *Client, method, p, key string, in any) (Page[T], error) {
	fields, err := request[map[string]jsontext.Value](ctx, c, method, p, in, http.StatusOK)
	if err != nil {
		return Page[T]{}, err
	}
	var out Page[T]
	if json.Unmarshal(fields[key], &out.Items) != nil || out.Items == nil || (fields["next"] != nil && json.Unmarshal(fields["next"], &out.Next) != nil) {
		return Page[T]{}, fmt.Errorf("%w: invalid %s page", weir.ErrUnexpected, key)
	}
	return out, nil
}

func list[T any](ctx context.Context, c *Client, method, p, key string, in any) ([]T, error) {
	out, err := page[T](ctx, c, method, p, key, in)
	return out.Items, err
}
