package cli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
)

// Output formats.
const (
	formatTable = "table"
	formatJSON  = "json"
)

// outputFlag adds -o, whose default is a table on a terminal and JSON
// otherwise.
func outputFlag(fs *flag.FlagSet, env Env) *string {
	def := formatJSON
	if env.IsTerminal {
		def = formatTable
	}
	return fs.String("o", def, "output format: table or json")
}

func checkFormat(f string) error {
	if f != formatTable && f != formatJSON {
		return usageErr("-o is table or json, not %q", f)
	}
	return nil
}

// isTerminal reports whether f is a character device, such as a terminal.
func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// columns are the fields a table shows for the items of each list, by the
// list's member name.
var columns = map[string][]string{
	"members":   {"id", "name", "email", "role", "disabled"},
	"apps":      {"id", "name", "disabled", "allowed", "ward_issuer", "ward_app_id", "revision"},
	"projects":  {"id", "name", "description"},
	"keys":      {"id", "name", "member_id", "application_id", "project_id", "admin", "end_users", "rpm", "tpm", "expires_at", "revoked_at", "last_used_at"},
	"providers": {"id", "name", "preset", "has_credential", "disabled", "disabled_reason"},
	"routes":    {"id", "name", "strategy", "stickiness", "targets"},
	"models":    {"name", "context_window", "price"},
	"budgets":   {"subject", "name", "limits"},
	"requests":  {"created_at", "application_id", "route", "provider", "upstream_model", "status", "input_tokens", "output_tokens", "cost", "cost_status", "duration_ms", "trace_id"},
	"entries":   {"created_at", "action", "resource", "resource_id"},
	"targets":   {"route", "provider", "model", "fallback", "partial", "refused"},
	"endpoints": {"id", "name", "format", "url", "events", "enabled"},
	"policies":  {"id", "name", "check_request", "check_response", "detectors", "moderation", "disabled"},
	"servers":   {"id", "name", "url", "enabled", "has_token", "rpm", "log_arguments"},
	"tools":     {"name", "title", "description"},
	"grants":    {"application_id", "tools", "updated_at"},
	"calls":     {"created_at", "application_id", "server", "tool", "outcome", "request_bytes", "result_bytes", "duration_ms", "trace_id"},
	"presets":   {"name", "platform", "auth", "endpoints"},
	"sources":   {"source", "models", "synced_at", "skipped", "added", "removed", "repriced", "error"},
	"results":   {"dialect", "ok", "status", "latency_ms", "error"},
	"quotas":    {"provider", "credential", "source", "windows", "balance", "currency", "exhausted", "rests_until", "read_at", "error"},
	"status":    {"provider", "model", "credential", "available", "cooling_until", "ttft_ms", "tokens_per_second", "samples"},
}

// printOutput writes an API response as JSON or as a table. A response
// with one list prints the list's items as rows; any other object prints
// as field and value pairs. A next page cursor goes to stderr.
func printOutput(env Env, format string, data []byte) error {
	if format == formatJSON || len(data) == 0 {
		return printJSON(env.Stdout, data)
	}
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(data, &obj); err != nil {
		return printJSON(env.Stdout, data)
	}
	name, items, ok := listOf(obj)
	if !ok {
		return printObject(env.Stdout, data)
	}
	if err := printRows(env.Stdout, name, items); err != nil {
		return err
	}
	var next string
	if v, ok := obj["next"]; ok && json.Unmarshal(v, &next) == nil && next != "" {
		_, _ = fmt.Fprintf(env.Stderr, "More: -after %s, or -all\n", plain(next))
	}
	return nil
}

// printTools prints the tools of an MCP server as rows, and what else the
// answer says of them to stderr.
func printTools(env Env, data []byte) error {
	var out struct {
		Tools   []map[string]jsontext.Value `json:"tools"`
		Skipped []struct {
			Name   string `json:"name"`
			Reason string `json:"reason"`
		} `json:"skipped"`
		ReadAt string `json:"read_at"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return printJSON(env.Stdout, data)
	}
	if err := printRows(env.Stdout, "tools", out.Tools); err != nil {
		return err
	}
	for _, s := range out.Skipped {
		_, _ = fmt.Fprintf(env.Stderr, "Left out: %s: %s\n", plain(s.Name), plain(s.Reason))
	}
	if out.Error != "" {
		_, _ = fmt.Fprintf(env.Stderr, "The last read failed: %s\n", plain(out.Error))
	} else if out.ReadAt == "" {
		_, _ = fmt.Fprintln(env.Stderr, "Not read yet: weir admin mcp-servers refresh <id>")
	}
	return nil
}

// listOf finds the one array member of a response, ignoring the paging
// cursor.
func listOf(obj map[string]jsontext.Value) (string, []map[string]jsontext.Value, bool) {
	var name string
	for k, v := range obj {
		if k == "next" {
			continue
		}
		if v.Kind() != '[' {
			return "", nil, false
		}
		if name != "" {
			return "", nil, false
		}
		name = k
	}
	if name == "" {
		return "", nil, false
	}
	var items []map[string]jsontext.Value
	if err := json.Unmarshal(obj[name], &items); err != nil {
		return "", nil, false
	}
	return name, items, true
}

func printRows(w io.Writer, name string, items []map[string]jsontext.Value) error {
	cols := columns[name]
	if cols == nil {
		cols = fieldsOf(items)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	head := make([]string, len(cols))
	for i, c := range cols {
		head[i] = plain(strings.ToUpper(strings.ReplaceAll(c, "_", " ")))
	}
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	for _, it := range items {
		cells := make([]string, len(cols))
		for i, c := range cols {
			cells[i] = cell(it[c])
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

// fieldsOf lists the fields of the items, sorted, for a list without
// preset columns.
func fieldsOf(items []map[string]jsontext.Value) []string {
	var out []string
	for _, it := range items {
		for k := range it {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	slices.Sort(out)
	return out
}

func printObject(w io.Writer, data []byte) error {
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(data, &obj); err != nil {
		return printJSON(w, data)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, k := range keys {
		fmt.Fprintf(tw, "%s\t%s\n", plain(k), cell(obj[k]))
	}
	return tw.Flush()
}

// plain makes text that weir answered with, some of which its callers choose,
// safe to show: a control character, such as one that starts a terminal's escape
// sequence, a line break or a tab, and any other that does not print is written
// as Go escapes it.
func plain(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if strconv.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
	}
	return b.String()
}

// cell renders a value for a table, with nothing in it that does not print.
func cell(v jsontext.Value) string { return plain(text(v)) }

// text renders a value: strings bare, null and absent as "-", a route's targets
// as provider/model or route:name, other lists and objects as compact JSON.
func text(v jsontext.Value) string {
	if len(v) == 0 {
		return "-"
	}
	switch v.Kind() {
	case 'n':
		return "-"
	case '"':
		var s string
		_ = json.Unmarshal(v, &s)
		if s == "" {
			return "-"
		}
		return s
	case '[':
		var targets []struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
			Route    string `json:"route"`
		}
		if json.Unmarshal(v, &targets) == nil && len(targets) > 0 && (targets[0].Provider != "" || targets[0].Route != "") {
			parts := make([]string, len(targets))
			for i, t := range targets {
				parts[i] = t.Provider + "/" + t.Model
				if t.Route != "" {
					parts[i] = "route:" + t.Route
				}
			}
			return strings.Join(parts, ",")
		}
		var strs []string
		if json.Unmarshal(v, &strs) == nil {
			if len(strs) == 0 {
				return "-"
			}
			return strings.Join(strs, ",")
		}
	}
	c := slices.Clone(v)
	if err := c.Compact(); err != nil {
		return string(v)
	}
	s := string(c)
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}
