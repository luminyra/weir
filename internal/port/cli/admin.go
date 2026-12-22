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
	"strconv"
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
  subject is key:<id>, member:<id or name>, application:<id or name> or project:<id or name>; a window is
  day, week, month or a duration such as 5h.
`

// Admin runs "weir admin <resource> <command>" against the admin API.
func Admin(ctx context.Context, args []string, env Env) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "help" {
		_, _ = io.WriteString(env.Stderr, adminUsage)
		return usageErr("weir admin needs a resource")
	}
	resource, args := args[0], args[1:]
	var conn connection
	fs := newFlags("weir admin "+resource, env)
	conn.flags(fs, env)
	data := fs.String("data", "", "request body, JSON")
	file := fs.String("f", "", "file holding the request body; - for standard input")
	model := fs.String("model", "", "model to test with (providers test)")
	dialect := fs.String("dialect", "", "endpoint to test (providers test); all when empty")
	credential := fs.String("credential", "", "credential to test with, by label or ID (providers test); the first enabled when empty")
	query := fs.String("query", "", "query string for list commands, such as member=alice")
	traceID := fs.String("trace", "", "the request of one trace ID (usage recent), as its logs and spans show it")
	limit := fs.Int("limit", 0, "rows per page of a list; the server's default when zero")
	after := fs.String("after", "", "cursor of the next page, from a previous list")
	all := fs.Bool("all", false, "fetch every page of a list")
	format := outputFlag(fs, env)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := checkFormat(*format); err != nil {
		return err
	}
	c, err := conn.client(env)
	if err != nil {
		return err
	}
	verb := "list"
	if len(pos) > 0 {
		verb, pos = pos[0], pos[1:]
	}
	base := "/weir/v1/admin/" + resource
	body := func(fields []string) ([]byte, error) { return requestBody(*data, *file, fields, env.Stdin) }
	var method, path string
	var payload []byte
	switch resource {
	case "presets":
		switch {
		case verb == "list" && len(pos) == 0:
			method, path = http.MethodGet, base
		case verb == "models" && len(pos) <= 1:
			method, path = http.MethodGet, base+"/models"
			if len(pos) == 1 {
				path += "?preset=" + url.QueryEscape(pos[0])
			}
		case verb == "routes" && len(pos) >= 1:
			payload, _ = json.Marshal(map[string]any{"provider": pos[0], "models": pos[1:]})
			method, path = http.MethodPost, base+"/routes"
		default:
			return usageErr("weir admin presets [models [<preset>] | routes <provider> [<model>...]]")
		}
	case "status", "audit", "mcp-calls":
		method, path = http.MethodGet, base
		if verb != "list" {
			return usageErr("weir admin %s takes no command", resource)
		}
	case "usage":
		method, path = http.MethodGet, base
		if verb == "recent" {
			path += "/recent"
		}
	case "alerts":
		method, path, payload, err = crud(verb, base, pos, body)
		if err != nil {
			return err
		}
		switch verb {
		case "test":
			if len(pos) != 1 {
				return usageErr("weir admin alerts test <id>")
			}
			method, path = http.MethodPost, base+"/"+url.PathEscape(pos[0])+"/test"
		case "enable", "disable":
			if len(pos) != 1 {
				return usageErr("weir admin alerts %s <id>", verb)
			}
			payload, _ = json.Marshal(map[string]bool{"enabled": verb == "enable"})
			method, path = http.MethodPatch, base+"/"+url.PathEscape(pos[0])
		}
	case "safety-policies":
		method, path, payload, err = crud(verb, base, pos, body)
		if err != nil {
			return err
		}
		if verb == "test" {
			if len(pos) < 1 {
				return usageErr("weir admin safety-policies test <id> text=<text>")
			}
			if payload, err = body(pos[1:]); err != nil {
				return err
			}
			method, path = http.MethodPost, base+"/"+url.PathEscape(pos[0])+"/test"
		}
	case "mcp-servers":
		method, path, payload, err = mcpServers(verb, base, pos, body)
		if err != nil {
			return err
		}
	case "apps", "members", "projects", "keys", "providers", "routes":
		method, path, payload, err = crud(verb, base, pos, body)
		if err != nil {
			return err
		}
		switch {
		case resource == "keys" && verb == "revoke":
			if len(pos) != 1 {
				return usageErr("weir admin keys revoke <id>")
			}
			method, path, payload = http.MethodPatch, base+"/"+url.PathEscape(pos[0]), []byte(`{"revoked":true}`)
		case resource == "routes" && verb == "status":
			if len(pos) != 1 {
				return usageErr("weir admin routes status <id>")
			}
			method, path = http.MethodGet, base+"/"+url.PathEscape(pos[0])+"/status"
		case resource == "providers" && verb == "quota":
			switch {
			case len(pos) == 0:
				method, path = http.MethodGet, "/weir/v1/admin/quota"
			case len(pos) == 1:
				method, path = http.MethodGet, base+"/"+url.PathEscape(pos[0])+"/quota"
			case len(pos) == 2 && pos[1] == "refresh":
				method, path = http.MethodPost, base+"/"+url.PathEscape(pos[0])+"/quota/refresh"
			default:
				return usageErr("weir admin providers quota [<id>] [refresh]")
			}
		case resource == "providers" && verb == "link":
			if len(pos) < 1 {
				return usageErr("weir admin providers link <id> [data]")
			}
			if payload, err = body(pos[1:]); err != nil {
				return err
			}
			return link(ctx, c, env, *format, base+"/"+url.PathEscape(pos[0])+"/oauth", payload)
		case resource == "providers" && verb == "test":
			if len(pos) != 1 || *model == "" {
				return usageErr("weir admin providers test <id> -model <model>")
			}
			payload, _ = json.Marshal(map[string]string{"model": *model, "dialect": *dialect, "credential": *credential})
			method, path = http.MethodPost, base+"/"+url.PathEscape(pos[0])+"/test"
		case resource == "providers" && verb == "credentials":
			if len(pos) < 1 {
				return usageErr("weir admin providers credentials <provider> list|get|add|update|remove")
			}
			sub, rest := "list", pos[1:]
			if len(rest) > 0 {
				sub, rest = rest[0], rest[1:]
			}
			switch sub {
			case "add":
				sub = "create"
			case "remove":
				sub = "delete"
			}
			method, path, payload, err = crud(sub, base+"/"+url.PathEscape(pos[0])+"/credentials", rest, body)
			if err != nil {
				return err
			}
			if method == "" {
				return usageErr("unknown command %q for provider credentials", sub)
			}
		}
	case "models":
		switch verb {
		case "list":
			method, path = http.MethodGet, base
		case "unpriced":
			method, path = http.MethodGet, base+"/unpriced"
		case "set", "create", "update":
			if len(pos) < 1 {
				return usageErr("weir admin models %s <name> [data]", verb)
			}
			if payload, err = body(pos[1:]); err != nil {
				return err
			}
			method, path = http.MethodPut, base+"/"+url.PathEscape(pos[0])
			if verb == "update" {
				method = http.MethodPatch // keeps the settings the data leaves out
			}
		case "delete":
			if len(pos) != 1 {
				return usageErr("weir admin models delete <name>")
			}
			method, path = http.MethodDelete, base+"/"+url.PathEscape(pos[0])
		default:
			return usageErr("unknown command %q for models", verb)
		}
	case "catalog":
		switch {
		case (verb == "list" || verb == "status") && len(pos) == 0:
			method, path = http.MethodGet, base
		case verb == "sync" && len(pos) == 0:
			method, path = http.MethodPost, base+"/sync"
		case verb == "get" && len(pos) == 1:
			method, path = http.MethodGet, base+"/models/"+url.PathEscape(pos[0])
		case verb == "get":
			return usageErr("weir admin catalog get <model>")
		}
	case "budgets":
		method, path, payload, err = budgets(verb, base, pos, body)
		if err != nil {
			return err
		}
	default:
		_, _ = io.WriteString(env.Stderr, adminUsage)
		return usageErr("unknown resource %q", resource)
	}
	if method == "" {
		return usageErr("unknown command %q for %s", verb, resource)
	}
	if *traceID != "" && (resource != "usage" || verb != "recent") {
		return usageErr("-trace applies to weir admin usage recent")
	}
	if method == http.MethodGet {
		q, err := url.ParseQuery(*query)
		if err != nil {
			return usageErr("-query: %v", err)
		}
		if *limit > 0 {
			q.Set("limit", strconv.Itoa(*limit))
		}
		if *after != "" {
			q.Set("after", *after)
		}
		if *traceID != "" {
			q.Set("trace_id", *traceID)
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
	}
	var out []byte
	if *all && method == http.MethodGet {
		out, err = fetchAll(ctx, c, path)
	} else {
		out, err = c.do(ctx, method, path, payload)
	}
	if err != nil {
		return err
	}
	if resource == "alerts" && (verb == "create" || verb == "update") {
		var created struct {
			Secret string `json:"secret"`
		}
		if json.Unmarshal(out, &created) == nil && created.Secret != "" {
			_, _ = fmt.Fprintf(env.Stderr, "The signing secret is shown only once; store it now.\n")
		}
	}
	if resource == "keys" && verb == "create" {
		var created struct {
			Key string `json:"key"`
		}
		if json.Unmarshal(out, &created) == nil && created.Key != "" {
			_, _ = fmt.Fprintf(env.Stderr, "The key is shown only once; store it now.\n")
		}
	}
	if method == http.MethodDelete {
		_, err = fmt.Fprintln(env.Stdout, "deleted")
		return err
	}
	if resource == "mcp-servers" && (verb == "tools" || verb == "refresh") && *format == formatTable {
		return printTools(env, out)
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

func crud(verb, base string, pos []string, body func([]string) ([]byte, error)) (method, path string, payload []byte, err error) {
	one := func() (string, error) {
		if len(pos) < 1 {
			return "", usageErr("%s needs an <id>", verb)
		}
		return base + "/" + url.PathEscape(pos[0]), nil
	}
	switch verb {
	case "list":
		return http.MethodGet, base, nil, nil
	case "get", "show":
		path, err = one()
		return http.MethodGet, path, nil, err
	case "create":
		payload, err = body(pos)
		return http.MethodPost, base, payload, err
	case "update":
		if path, err = one(); err != nil {
			return "", "", nil, err
		}
		payload, err = body(pos[1:])
		return http.MethodPatch, path, payload, err
	case "delete", "rm":
		path, err = one()
		return http.MethodDelete, path, nil, err
	}
	return "", "", nil, nil // a resource-specific verb
}

func mcpServers(verb, base string, pos []string, body func([]string) ([]byte, error)) (method, path string, payload []byte, err error) {
	want := func(n int, usage string) error {
		if len(pos) != n {
			return usageErr("weir admin mcp-servers %s", usage)
		}
		path = base + "/" + url.PathEscape(pos[0])
		return nil
	}
	switch verb {
	case "enable", "disable":
		err = want(1, verb+" <id>")
		payload, _ = json.Marshal(map[string]bool{"enabled": verb == "enable"})
		return http.MethodPatch, path, payload, err
	case "tools":
		err = want(1, "tools <id>")
		return http.MethodGet, path + "/tools", nil, err
	case "refresh":
		err = want(1, "refresh <id>")
		return http.MethodPost, path + "/refresh", nil, err
	case "grants":
		err = want(1, "grants <id>")
		return http.MethodGet, path + "/grants", nil, err
	case "grant":
		if len(pos) < 3 {
			return "", "", nil, usageErr(`weir admin mcp-servers grant <id> <app> <tool>...; "*" for all tools`)
		}
		payload, _ = json.Marshal(map[string][]string{"tools": pos[2:]})
		return http.MethodPut, base + "/" + url.PathEscape(pos[0]) + "/grants/" + url.PathEscape(pos[1]), payload, nil
	case "revoke":
		if err = want(2, "revoke <id> <app>"); err != nil {
			return "", "", nil, err
		}
		return http.MethodDelete, path + "/grants/" + url.PathEscape(pos[1]), nil, nil
	}
	return crud(verb, base, pos, body)
}

func budgets(verb, base string, pos []string, body func([]string) ([]byte, error)) (method, path string, payload []byte, err error) {
	switch verb {
	case "list":
		return http.MethodGet, base, nil, nil
	case "get", "delete":
		if len(pos) != 1 {
			return "", "", nil, usageErr("weir admin budgets %s <subject>", verb)
		}
		method = http.MethodGet
		if verb == "delete" {
			method = http.MethodDelete
		}
		return method, base + "/" + url.PathEscape(pos[0]), nil, nil
	case "set":
		if len(pos) < 1 {
			return "", "", nil, usageErr("weir admin budgets set <subject> <window>=<usd>...")
		}
		path = base + "/" + url.PathEscape(pos[0])
		if len(pos) == 1 {
			payload, err = body(nil)
			return http.MethodPut, path, payload, err
		}
		type limit struct {
			Window string `json:"window"`
			Max    string `json:"max"`
		}
		var limits []limit
		for _, p := range pos[1:] {
			w, m, ok := strings.Cut(p, "=")
			if !ok || w == "" || m == "" {
				return "", "", nil, usageErr("a limit is <window>=<usd>, such as month=200, not %q", p)
			}
			limits = append(limits, limit{w, strings.TrimPrefix(m, "$")})
		}
		payload, err = json.Marshal(map[string]any{"limits": limits})
		return http.MethodPut, path, payload, err
	}
	return "", "", nil, usageErr("unknown command %q for budgets", verb)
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
		return fmt.Errorf("unexpected response: %s", out)
	}
	_, _ = fmt.Fprintf(env.Stderr, "Open %s and approve (code %s); waiting up to %ds.\n", d.URL, d.Code, d.ExpiresIn)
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
