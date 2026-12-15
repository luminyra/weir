package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const meUsage = `usage: weir me [keys [create [data] | revoke <id>] | budgets] [flags]

  weir me                     who the key or token is of
  weir me keys                your keys; with a ward token, those of every application
  weir me keys create [data]  a key for yourself, with a ward token: name, application,
                              project, allowed, rpm, expires_at; the project defaults
                              to the one of the ward organization you act for
  weir me keys revoke <id>    revoke one of your keys
  weir me budgets             the budgets you spend against

  -token or WEIR_TOKEN passes a ward access token instead of a key, when ward
  signs weir's members in.
`

// Me runs "weir me": what a member may see and do of their own.
func Me(ctx context.Context, args []string, env Env) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "help") {
		_, _ = io.WriteString(env.Stderr, meUsage)
		return usageErr("weir me -h")
	}
	var conn connection
	fs := newFlags("weir me", env)
	conn.flags(fs, env)
	data := fs.String("data", "", "request body, JSON")
	file := fs.String("f", "", "file holding the request body; - for standard input")
	format := outputFlag(fs, env)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := checkFormat(*format); err != nil {
		return err
	}
	var method, path string
	var payload []byte
	switch {
	case len(pos) == 0:
		method, path = http.MethodGet, "/weir/v1/me"
	case pos[0] == "budgets" && len(pos) == 1:
		method, path = http.MethodGet, "/weir/v1/me/budgets"
	case pos[0] == "keys" && len(pos) == 1:
		method, path = http.MethodGet, "/weir/v1/me/keys"
	case pos[0] == "keys" && pos[1] == "create":
		method, path = http.MethodPost, "/weir/v1/me/keys"
		if payload, err = requestBody(*data, *file, pos[2:], env.Stdin); err != nil {
			return err
		}
		if payload == nil {
			payload = []byte("{}")
		}
	case pos[0] == "keys" && pos[1] == "revoke" && len(pos) == 3:
		method, path = http.MethodDelete, "/weir/v1/me/keys/"+url.PathEscape(pos[2])
	default:
		_, _ = io.WriteString(env.Stderr, meUsage)
		return usageErr("unknown command %q", pos)
	}
	c, err := conn.client(env)
	if err != nil {
		return err
	}
	out, err := c.do(ctx, method, path, payload)
	if err != nil {
		return err
	}
	if method == http.MethodPost {
		var created struct {
			Key string `json:"key"`
		}
		if json.Unmarshal(out, &created) == nil && created.Key != "" {
			_, _ = fmt.Fprintf(env.Stderr, "The key is shown only once; store it now.\n")
		}
	}
	return printOutput(env, *format, out)
}
