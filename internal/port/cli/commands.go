package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// command is one command of an admin resource: what it takes and the
// request it sends.
type command struct {
	verb string
	// usage shows the arguments, for the error when they do not fit.
	usage  string
	method string
	// path is below the resource's own, or below the admin API's when top is
	// set; each * is an argument, in order.
	path string
	top  bool
	// body builds the request body from the arguments the path leaves. When
	// it is nil, there may be none.
	body func(in input, args []string, stdin io.Reader) ([]byte, error)
	// flags are the flags it takes besides those of every command.
	flags []string
	// query is the name of the parameter an optional last argument sets.
	query string
	// once is the field of the answer that is shown only once, if any.
	once string
	// table prints the answer in table form, when printOutput does not do.
	table func(Env, []byte) error
	// run replaces the one request.
	run func(ctx context.Context, c *client, env Env, format, path string, payload []byte) error
}

// everyCommand are the flags that every command takes.
var everyCommand = []string{"server", "key", "token", "o"}

var (
	bodyFlags = []string{"data", "f"}
	pageFlags = []string{"query", "limit", "after", "all"}
)

// adminCommands are the commands of each resource. adminVerb tells how the
// two-word ones are written.
var adminCommands = map[string][]command{
	"apps": crud,
	"members": append(crud[:len(crud):len(crud)],
		command{verb: "readmit", usage: "<id> confirm=true", method: http.MethodPost, path: "/*/readmit", body: data, flags: bodyFlags}),
	"projects": crud,
	"keys": append(withOnce(crud, "key"),
		command{verb: "revoke", usage: "<id>", method: http.MethodPatch, path: "/*", body: always(`{"revoked":true}`)}),
	"providers": append(crud[:len(crud):len(crud)],
		command{verb: "test", usage: "<id> -model <model>", method: http.MethodPost, path: "/*/test", body: testBody, flags: []string{"model", "dialect", "credential"}},
		command{verb: "link", usage: "<id> [data]", path: "/*/oauth", body: data, flags: bodyFlags, run: link},
		command{verb: "quota", usage: "[<id>] [refresh]", method: http.MethodGet, path: "/*/quota"},
		command{verb: "quota all", method: http.MethodGet, path: "/quota", top: true},
		command{verb: "quota refresh", method: http.MethodPost, path: "/*/quota/refresh"},
		command{verb: "credentials list", usage: "<provider>", method: http.MethodGet, path: "/*/credentials"},
		command{verb: "credentials get", usage: "<provider> get <credential>", method: http.MethodGet, path: "/*/credentials/*"},
		command{verb: "credentials create", usage: "<provider> add [data]", method: http.MethodPost, path: "/*/credentials", body: data, flags: bodyFlags},
		command{verb: "credentials update", usage: "<provider> update <credential> [data]", method: http.MethodPatch, path: "/*/credentials/*", body: data, flags: bodyFlags},
		command{verb: "credentials delete", usage: "<provider> remove <credential>", method: http.MethodDelete, path: "/*/credentials/*"}),
	"routes": append(crud[:len(crud):len(crud)],
		command{verb: "status", usage: "<id>", method: http.MethodGet, path: "/*/status"}),
	"models": {
		{verb: "list", method: http.MethodGet, flags: pageFlags},
		{verb: "unpriced", method: http.MethodGet, path: "/unpriced"},
		{verb: "set", usage: "<name> [data]", method: http.MethodPut, path: "/*", body: data, flags: bodyFlags},
		{verb: "create", usage: "<name> [data]", method: http.MethodPut, path: "/*", body: data, flags: bodyFlags},
		// PATCH keeps the settings the data leaves out.
		{verb: "update", usage: "<name> [data]", method: http.MethodPatch, path: "/*", body: data, flags: bodyFlags},
		{verb: "delete", usage: "<name>", method: http.MethodDelete, path: "/*"},
	},
	"alerts": append(withOnce(crud, "secret"),
		command{verb: "test", usage: "<id>", method: http.MethodPost, path: "/*/test"},
		enable, disable),
	"safety-policies": append(crud[:len(crud):len(crud)],
		command{verb: "test", usage: "<id> text=<text>", method: http.MethodPost, path: "/*/test", body: data, flags: bodyFlags}),
	"mcp-servers": append(crud[:len(crud):len(crud)],
		enable, disable,
		command{verb: "tools", usage: "<id>", method: http.MethodGet, path: "/*/tools", table: printTools},
		command{verb: "refresh", usage: "<id>", method: http.MethodPost, path: "/*/refresh", table: printTools},
		command{verb: "grants", usage: "<id>", method: http.MethodGet, path: "/*/grants"},
		command{verb: "grant", usage: `<id> <app> <tool>...; "*" for all tools`, method: http.MethodPut, path: "/*/grants/*", body: toolsBody},
		command{verb: "revoke", usage: "<id> <app>", method: http.MethodDelete, path: "/*/grants/*"}),
	"mcp-calls": {{verb: "list", method: http.MethodGet, flags: pageFlags}},
	"budgets": {
		{verb: "list", method: http.MethodGet, flags: pageFlags},
		{verb: "get", usage: "<subject>", method: http.MethodGet, path: "/*"},
		{verb: "set", usage: "<subject> <window>=<usd>...", method: http.MethodPut, path: "/*", body: limitsBody, flags: bodyFlags},
		{verb: "delete", usage: "<subject>", method: http.MethodDelete, path: "/*"},
	},
	"catalog": {
		{verb: "list", method: http.MethodGet},
		{verb: "status", method: http.MethodGet},
		{verb: "sync", method: http.MethodPost, path: "/sync"},
		{verb: "get", usage: "<model>", method: http.MethodGet, path: "/models/*"},
	},
	"presets": {
		{verb: "list", method: http.MethodGet},
		{verb: "models", usage: "[<preset>]", method: http.MethodGet, path: "/models", query: "preset"},
		{verb: "routes", usage: "<provider> [<model>...]", method: http.MethodPost, path: "/routes", body: presetRoutesBody},
	},
	"usage": {
		{verb: "list", method: http.MethodGet, flags: []string{"query"}},
		{verb: "recent", method: http.MethodGet, path: "/recent", flags: append([]string{"trace"}, pageFlags...)},
	},
	"audit":  {{verb: "list", method: http.MethodGet, flags: pageFlags}},
	"status": {{verb: "list", method: http.MethodGet}},
}

// crud are the commands that most resources have.
var crud = []command{
	{verb: "list", method: http.MethodGet, flags: pageFlags},
	{verb: "get", usage: "<id>", method: http.MethodGet, path: "/*"},
	{verb: "create", usage: "[data]", method: http.MethodPost, body: data, flags: bodyFlags},
	{verb: "update", usage: "<id> [data]", method: http.MethodPatch, path: "/*", body: data, flags: bodyFlags},
	{verb: "delete", usage: "<id>", method: http.MethodDelete, path: "/*"},
}

var (
	enable  = command{verb: "enable", usage: "<id>", method: http.MethodPatch, path: "/*", body: always(`{"enabled":true}`)}
	disable = command{verb: "disable", usage: "<id>", method: http.MethodPatch, path: "/*", body: always(`{"enabled":false}`)}
)

// withOnce returns commands whose create and update answer with a field
// that is shown only once.
func withOnce(commands []command, field string) []command {
	out := slices.Clone(commands)
	for i, c := range out {
		if c.verb == "create" || c.verb == "update" {
			out[i].once = field
		}
	}
	return out
}

// adminVerb returns the command that the arguments name, list when they
// name none, and what is left of them. The commands of a provider's
// credentials and quota follow the provider: credentials <id> update <cred>.
func adminVerb(resource string, args []string) (string, []string) {
	if len(args) == 0 {
		return "list", nil
	}
	verb, args := unalias(args[0]), args[1:]
	switch {
	case resource != "providers":
	case verb == "credentials" && len(args) > 1:
		return verb + " " + unalias(args[1]), slices.Concat(args[:1], args[2:])
	case verb == "credentials":
		return "credentials list", args
	case verb == "quota" && len(args) == 0:
		return "quota all", nil
	case verb == "quota" && len(args) == 2 && args[1] == "refresh":
		return "quota refresh", args[:1]
	}
	return verb, args
}

func unalias(verb string) string {
	switch verb {
	case "show":
		return "get"
	case "add":
		return "create"
	case "rm", "remove":
		return "delete"
	}
	return verb
}

// name is the command as it is written after "weir admin".
func (c command) name(resource string) string {
	verb, _, _ := strings.Cut(c.verb, " ")
	return resource + " " + verb
}

// checkFlags refuses a flag that the command would ignore.
func (c command) checkFlags(fs *flag.FlagSet, resource string) (err error) {
	fs.Visit(func(f *flag.Flag) {
		if err == nil && !slices.Contains(everyCommand, f.Name) && !slices.Contains(c.flags, f.Name) {
			err = usageErr("-%s does not apply to weir admin %s", f.Name, c.name(resource))
		}
	})
	return err
}

// errArguments reports arguments that do not fit the command.
var errArguments = errors.New("arguments")

// request returns the path and the body that args and the flags ask for.
func (c command) request(resource string, args []string, in input, stdin io.Reader) (path string, payload []byte, err error) {
	parts := strings.Split(c.path, "*")
	if len(args) < len(parts)-1 {
		return "", nil, errArguments
	}
	path = "/weir/v1/admin"
	if !c.top {
		path += "/" + resource
	}
	for i, part := range parts {
		path += part
		if i < len(parts)-1 {
			path, args = path+url.PathEscape(args[0]), args[1:]
		}
	}
	q, err := in.query()
	if err != nil {
		return "", nil, err
	}
	switch {
	case c.body != nil:
		payload, err = c.body(in, args, stdin)
	case c.query != "" && len(args) == 1:
		q.Set(c.query, args[0])
	case len(args) > 0:
		err = errArguments
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path, payload, err
}

// input holds the flags that only some commands take.
type input struct {
	data, file                 string
	model, dialect, credential string
	params, trace, after       string
	limit                      int
	all                        bool
}

func (in *input) flags(fs *flag.FlagSet) {
	fs.StringVar(&in.data, "data", "", "request body, JSON")
	fs.StringVar(&in.file, "f", "", "file holding the request body; - for standard input")
	fs.StringVar(&in.model, "model", "", "model to test with (providers test)")
	fs.StringVar(&in.dialect, "dialect", "", "endpoint to test (providers test); all when empty")
	fs.StringVar(&in.credential, "credential", "", "credential to test with, by label or ID (providers test); the first enabled when empty")
	fs.StringVar(&in.params, "query", "", "query string for list commands, such as member=alice")
	fs.StringVar(&in.trace, "trace", "", "the request of one trace ID (usage recent), as its logs and spans show it")
	fs.IntVar(&in.limit, "limit", 0, "rows per page of a list; the server's default when zero")
	fs.StringVar(&in.after, "after", "", "cursor of the next page, from a previous list")
	fs.BoolVar(&in.all, "all", false, "fetch every page of a list")
}

// query returns the parameters of a list.
func (in *input) query() (url.Values, error) {
	q, err := url.ParseQuery(in.params)
	if err != nil {
		return nil, usageErr("-query: %v", err)
	}
	if in.limit > 0 {
		q.Set("limit", strconv.Itoa(in.limit))
	}
	if in.after != "" {
		q.Set("after", in.after)
	}
	if in.trace != "" {
		q.Set("trace_id", in.trace)
	}
	return q, nil
}

// data builds the body from -data, -f or field=value pairs.
func data(in input, args []string, stdin io.Reader) ([]byte, error) {
	return requestBody(in.data, in.file, args, stdin)
}

// always builds the same body of no arguments.
func always(body string) func(input, []string, io.Reader) ([]byte, error) {
	return func(_ input, args []string, _ io.Reader) ([]byte, error) {
		if len(args) > 0 {
			return nil, errArguments
		}
		return []byte(body), nil
	}
}

func testBody(in input, args []string, _ io.Reader) ([]byte, error) {
	if len(args) > 0 || in.model == "" {
		return nil, errArguments
	}
	return json.Marshal(map[string]string{"model": in.model, "dialect": in.dialect, "credential": in.credential})
}

func toolsBody(_ input, args []string, _ io.Reader) ([]byte, error) {
	if len(args) == 0 {
		return nil, errArguments
	}
	return json.Marshal(map[string][]string{"tools": args})
}

func presetRoutesBody(_ input, args []string, _ io.Reader) ([]byte, error) {
	if len(args) == 0 {
		return nil, errArguments
	}
	return json.Marshal(map[string]any{"provider": args[0], "models": args[1:]})
}

// limitsBody builds a budget from <window>=<usd> pairs, or from -data or -f.
func limitsBody(in input, args []string, stdin io.Reader) ([]byte, error) {
	if len(args) == 0 || in.data != "" || in.file != "" {
		return requestBody(in.data, in.file, args, stdin)
	}
	type limit struct {
		Window string `json:"window"`
		Max    string `json:"max"`
	}
	limits := make([]limit, len(args))
	for i, p := range args {
		w, m, ok := strings.Cut(p, "=")
		if !ok || w == "" || m == "" {
			return nil, usageErr("a limit is <window>=<usd>, such as month=200, not %q", p)
		}
		limits[i] = limit{w, strings.TrimPrefix(m, "$")}
	}
	return json.Marshal(map[string]any{"limits": limits})
}
