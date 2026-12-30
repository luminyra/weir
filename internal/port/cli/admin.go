package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/resil"
)

const adminUsage = `usage: weir admin <resource> <command> [flags]

  apps|members|projects|keys|providers|routes  list | get <id> | create [data] | update <id> [data] | delete <id>
  keys revoke <id>                        revoke a key
  providers test <id> -model <model>      send a test request; -credential picks the key
  providers link <id> [data]              link a Grok subscription (grok-oauth) by device sign-in:
                                          prints the link to approve, waits for it and adds the
                                          credential; data: label, max_concurrency, min_interval_ms
  providers quota [<id>] [refresh]        balances and allowance windows, of all or one provider;
                                          refresh reads them now
  routes status <id>                      each target and credential: available, cooling, speed
  providers credentials <id>              list | get <cred> | add [data] | update <cred> [data] | remove <cred>:
                                          the provider's key pool; data: label, secret, weight, disabled,
                                          max_concurrency, min_interval_ms, search_min_interval_ms,
                                          price_rate, spend_cap
  models                                  list | unpriced | set <name> [data] | update <name> [data] | delete <name>:
                                          price, context_window, max_output_tokens; set replaces, update merges
  alerts                                  list | get | create | update | delete, as above; test <id>;
                                          enable <id> | disable <id>: an endpoint is sent nothing
                                          until enabled (enabled=true)
  safety-policies                         list | get | create | update | delete, as above; test <id> text=<text>
                                          shows what a policy does with a text; assign one with
                                          safety_policy=<id> on an app or a route, null for none
  mcp-servers                             list | get | create | update | delete, as above; enable <id> |
                                          disable <id>; tools <id> | refresh <id>: what it offers;
                                          grants <id> | grant <id> <app> <tool>... | revoke <id> <app>:
                                          who may use it, "*" for all its tools
  mcp-calls                               the calls of MCP tools; -query filters by application,
                                          member, server and outcome
  budgets                                 list | get <subject> | set <subject> <window>=<usd>... | delete <subject>
  catalog                                 status | sync | get <model>: the synced models.dev and LiteLLM catalogs
  presets                                 the provider presets; models [<preset>] lists the built-in models
                                          and prices; routes <provider> [<model>...] creates their routes
  usage | audit | status                  read; usage recent lists requests, -trace keeps the
                                          one of a trace ID

  Lists come in pages: -limit sets the page size, -after the cursor a previous
  page printed, and -all fetches every page. -o table|json picks the output;
  tables are the default on a terminal and JSON otherwise.

  An <id> is an ID or a name. [data] is -data JSON, -f file ("-" for standard
  input), or field=value pairs whose values are JSON or else strings. A budget
  subject is key:<id>, member:<id or name>, application:<id or name>, resources:<id or name> or project:<id or name>; a window is
  day, week, month or a duration such as 5h.
`

// Admin runs "weir admin <resource> <command>" against the admin API.
func Admin(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "help" {
		_, _ = io.WriteString(env.Stderr, adminUsage)
		return usageErr("weir admin needs a resource")
	}
	resource, args := args[0], args[1:]
	commands, ok := adminCommands[resource]
	if !ok {
		_, _ = io.WriteString(env.Stderr, adminUsage)
		return usageErr("unknown resource %q", resource)
	}
	var conn connection
	var in input
	fs := newFlags("weir admin "+resource, env)
	conn.flags(fs, env)
	in.flags(fs)
	format := outputFlag(fs, env)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := checkFormat(*format); err != nil {
		return err
	}
	verb, pos := adminVerb(resource, pos)
	i := slices.IndexFunc(commands, func(c command) bool { return c.verb == verb })
	if i < 0 {
		return usageErr("unknown command %q for %s", verb, resource)
	}
	cmd := commands[i]
	if err := cmd.checkFlags(fs, resource); err != nil {
		return err
	}
	path, payload, err := cmd.request(resource, pos, in, env.Stdin)
	if err != nil {
		if errors.Is(err, errArguments) {
			return usageErr("weir admin %s", strings.TrimSpace(cmd.name(resource)+" "+cmd.usage))
		}
		return err
	}
	c, err := conn.client(env)
	if err != nil {
		return err
	}
	if cmd.run != nil {
		return cmd.run(ctx, c, env, *format, path, payload)
	}
	var out []byte
	if in.all {
		out, err = fetchAll(ctx, c, path)
	} else {
		out, err = c.do(ctx, cmd.method, path, payload)
	}
	if err != nil {
		return err
	}
	if cmd.once != "" {
		var created map[string]jsontext.Value
		if v := ""; json.Unmarshal(out, &created) == nil && json.Unmarshal(created[cmd.once], &v) == nil && v != "" {
			_, _ = fmt.Fprintf(env.Stderr, "The %s is shown only once; store it now.\n", strings.Replace(cmd.once, "secret", "signing secret", 1))
		}
	}
	switch {
	case cmd.method == http.MethodDelete:
		_, err = fmt.Fprintln(env.Stdout, "deleted")
		return err
	case cmd.table != nil && *format == formatTable:
		return cmd.table(env, out)
	}
	return printOutput(env, *format, out)
}

// fetchAll follows a list's next cursors and joins the pages.
func fetchAll(ctx context.Context, c *client, path string) ([]byte, error) {
	var name string
	var items []jsontext.Value
	for page := path; ; {
		data, err := c.do(ctx, http.MethodGet, page, nil)
		if err != nil {
			return nil, err
		}
		var obj map[string]jsontext.Value
		if err := json.Unmarshal(data, &obj); err != nil {
			return data, nil
		}
		var next string
		for k, v := range obj {
			switch {
			case k == "next":
				_ = json.Unmarshal(v, &next)
			case v.Kind() == '[':
				var part []jsontext.Value
				if err := json.Unmarshal(v, &part); err != nil {
					return nil, err
				}
				name, items = k, append(items, part...)
			}
		}
		if next == "" || name == "" {
			if items == nil {
				items = []jsontext.Value{}
			}
			return json.Marshal(map[string]any{name: items})
		}
		u, err := url.Parse(page)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("after", next)
		u.RawQuery = q.Encode()
		page = u.String()
	}
}

// stringFields are the fields whose values are strings even when they
// look like numbers, such as price_rate=0.5.
var stringFields = []string{"price_rate", "text", "token"}

// requestBody builds a JSON body from -data, -f or field=value pairs.
func requestBody(data, file string, fields []string, stdin io.Reader) ([]byte, error) {
	switch {
	case data != "" && (file != "" || len(fields) > 0), file != "" && len(fields) > 0:
		return nil, usageErr("give the body one way: -data, -f or field=value pairs")
	case data != "":
		return checkJSON([]byte(data))
	case file == "-":
		b, err := io.ReadAll(stdin)
		if err != nil {
			return nil, err
		}
		return checkJSON(b)
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		return checkJSON(b)
	}
	obj := map[string]jsontext.Value{}
	names := make([]string, 0, len(fields))
	for _, f := range fields {
		k, v, ok := strings.Cut(f, "=")
		if !ok || k == "" {
			return nil, usageErr("expected field=value, not %q", f)
		}
		val := jsontext.Value(v)
		if !val.IsValid() || slices.Contains(stringFields, k) {
			val, _ = json.Marshal(v)
		}
		if !slices.Contains(names, k) {
			names = append(names, k)
		}
		obj[k] = val
	}
	out := []byte{'{'}
	for i, k := range names {
		if i > 0 {
			out = append(out, ',')
		}
		key, _ := json.Marshal(k)
		out = append(out, key...)
		out = append(out, ':')
		out = append(out, obj[k]...)
	}
	return append(out, '}'), nil
}

func checkJSON(b []byte) ([]byte, error) {
	if !jsontext.Value(b).IsValid() {
		return nil, usageErr("the request body is not valid JSON")
	}
	return b, nil
}

// link runs a device sign-in for a provider: it starts it, prints the
// page to approve on, and completes it as soon as the approval lands.
func link(ctx context.Context, c *client, env Env, format, path string, payload []byte) error {
	out, err := c.do(ctx, http.MethodPost, path+"/start", []byte(`{}`))
	if err != nil {
		return err
	}
	var d struct {
		URL       string `json:"authorization_url"`
		Code      string `json:"user_code"`
		ExpiresIn int    `json:"expires_in"`
		Interval  int    `json:"interval"`
	}
	if err := json.Unmarshal(out, &d); err != nil || d.URL == "" {
		return fmt.Errorf("unexpected response: %s", plain(string(out)))
	}
	_, _ = fmt.Fprintf(env.Stderr, "Open %s and approve (code %s); waiting up to %ds.\n", plain(d.URL), plain(d.Code), d.ExpiresIn)
	deadline := time.Now().Add(time.Duration(d.ExpiresIn) * time.Second)
	wait := time.Duration(max(d.Interval, 2)) * time.Second
	if payload == nil {
		payload = []byte(`{}`)
	}
	for {
		if !resil.Sleep(ctx, wait) {
			return ctx.Err()
		}
		out, err = c.do(ctx, http.MethodPost, path+"/complete", payload)
		if err != nil {
			return err
		}
		var r struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(out, &r) != nil || r.Status != "pending" {
			return printOutput(env, format, out)
		}
		if time.Now().After(deadline) {
			return errors.New("the sign-in was not approved in time; run link again")
		}
	}
}
