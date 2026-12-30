// Package cli is weir's command line beyond serving: the admin API client,
// usage reports and the connect command that points coding tools at weir.
package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Env reads the environment; tests replace it.
type Env struct {
	Lookup func(string) (string, bool)
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Home is the user's home directory.
	Home string
	HTTP *http.Client
	// IsTerminal is true when Stdout is a terminal, where output defaults
	// to tables.
	IsTerminal bool
}

// DefaultEnv is the process environment.
func DefaultEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{Lookup: os.LookupEnv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Home: home,
		HTTP: &http.Client{Timeout: 2 * time.Minute}, IsTerminal: isTerminal(os.Stdout)}
}

func (e Env) get(name string) string {
	if e.Lookup == nil {
		return ""
	}
	v, _ := e.Lookup(name)
	return v
}

// ErrUsage marks a command line mistake.
var ErrUsage = errors.New("usage")

func usageErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
}

// client calls the admin API.
type client struct {
	server, key string
	http        *http.Client
}

// connection holds the flags every API command takes.
type connection struct{ server, key, token string }

func (c *connection) flags(fs *flag.FlagSet, env Env) {
	server := env.get("WEIR_SERVER")
	if server == "" {
		server = "http://localhost:8080"
	}
	fs.StringVar(&c.server, "server", server, "weir's address (WEIR_SERVER)")
	// The secrets are read from the environment after parsing, so that
	// -h does not print them as defaults.
	fs.StringVar(&c.key, "key", "", "API key (default WEIR_KEY)")
	fs.StringVar(&c.token, "token", "", "ward access token, when ward signs weir's members in (default WEIR_TOKEN)")
}

func (c *connection) client(env Env) (*client, error) {
	// A flag wins over the environment; a key over a token.
	credential := cmp.Or(c.key, c.token, env.get("WEIR_KEY"), env.get("WEIR_TOKEN"))
	if credential == "" {
		return nil, usageErr("an API key or a ward access token is required: set WEIR_KEY or WEIR_TOKEN, or pass -key or -token")
	}
	hc := env.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	return &client{server: strings.TrimRight(c.server, "/"), key: credential, http: hc}, nil
}

// APIError is an error the API answered with.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("%d: %s", e.Status, plain(e.Message)) }

// do sends a request and returns the response body.
func (c *client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, &APIError{Status: resp.StatusCode, Message: errorMessage(data)}
	}
	return data, nil
}

// errorMessage finds the message of an error body.
func errorMessage(data []byte) string {
	var v struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
	}
	if json.Unmarshal(data, &v) == nil {
		if v.Message != "" {
			return v.Message
		}
		switch e := v.Error.(type) {
		case string:
			return e
		case map[string]any:
			if m, ok := e["message"].(string); ok {
				return m
			}
		}
	}
	return strings.TrimSpace(string(data))
}

// printJSON writes a JSON body indented.
func printJSON(w io.Writer, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	v := jsontext.Value(bytes.Clone(data))
	if err := v.Indent(jsontext.WithIndent("  ")); err != nil {
		_, err = w.Write(data)
		return err
	}
	_, err := fmt.Fprintf(w, "%s\n", v)
	return err
}

// parse parses flags that may come after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func newFlags(name string, env Env) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	return fs
}
