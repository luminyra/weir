package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const connectUsage = "weir connect claude-code|codex [-server URL] [-key KEY] [-file PATH] [-undo]"

// Connect runs "weir connect <tool>": it points Claude Code or Codex at
// weir, keeping the rest of the tool's settings as they are, and -undo puts
// back what it changed.
func Connect(_ context.Context, args []string, env Env) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return usageErr(connectUsage)
	}
	tool, args := args[0], args[1:]
	var conn connection
	fset := newFlags("weir connect "+tool, env)
	conn.flags(fset, env)
	file := fset.String("file", "", "settings file to change; default the tool's own")
	undo := fset.Bool("undo", false, "put back what an earlier connect changed")
	if _, err := parse(fset, args); err != nil {
		return err
	}
	conn.key = cmp.Or(conn.key, env.get("WEIR_KEY"))
	server := strings.TrimRight(conn.server, "/")
	switch tool {
	case "claude-code", "claude":
		path := *file
		if path == "" {
			path = filepath.Join(env.Home, ".claude", "settings.json")
		}
		if *undo {
			if err := undoClaude(path); err != nil {
				return err
			}
			_, err := fmt.Fprintf(env.Stdout, "Claude Code no longer uses weir (%s restored).\n", path)
			return err
		}
		if conn.key == "" {
			return usageErr("Claude Code needs a key: set WEIR_KEY or pass -key")
		}
		if err := connectClaude(path, server, conn.key); err != nil {
			return err
		}
		_, err := fmt.Fprintf(env.Stdout, "Claude Code now uses weir at %s (%s). Undo with: weir connect claude-code -undo\n", server, path)
		return err
	case "codex":
		path := *file
		if path == "" {
			path = filepath.Join(env.Home, ".codex", "config.toml")
		}
		if *undo {
			if err := undoCodex(path); err != nil {
				return err
			}
			_, err := fmt.Fprintf(env.Stdout, "Codex no longer uses weir (%s restored).\n", path)
			return err
		}
		if err := connectCodex(path, server+"/v1"); err != nil {
			return err
		}
		key := conn.key
		if key == "" {
			key = "<your weir key>"
		}
		_, err := fmt.Fprintf(env.Stdout, "Codex now uses weir at %s/v1 (%s). Set the key in your shell:\n\n  export WEIR_API_KEY=%s\n\nUndo with: weir connect codex -undo\n", server, path, key)
		return err
	}
	return usageErr("unknown tool %q; %s", tool, connectUsage)
}

// --- Claude Code: ~/.claude/settings.json ---

// claudeEnv are the variables connect manages; an empty value removes
// one, so that an API key set earlier does not win over weir's.
func claudeEnv(server, key string) []member {
	return []member{
		{"ANTHROPIC_BASE_URL", mustString(server)},
		{"ANTHROPIC_AUTH_TOKEN", mustString(key)},
		{"ANTHROPIC_API_KEY", nil},
	}
}

// claudeState is what connect changed, for undo: each variable's earlier
// value, null when it was absent.
type claudeState struct {
	Env map[string]*string `json:"env"`
}

func statePath(path string) string { return path + ".weir-undo.json" }

func connectClaude(path, server, key string) error {
	data, mode, err := readFile(path)
	if err != nil {
		return err
	}
	current, err := claudeVars(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	// Keep the state of the first connect, so that undo after two
	// connects restores the original.
	if _, err := os.Stat(statePath(path)); errors.Is(err, fs.ErrNotExist) {
		state := claudeState{Env: map[string]*string{}}
		for _, m := range claudeEnv("", "") {
			state.Env[m.name] = nil
			if v, ok := current[m.name]; ok {
				state.Env[m.name] = &v
			}
		}
		saved, _ := json.Marshal(state, jsontext.WithIndent("  "))
		if err := writeFile(statePath(path), saved, 0o600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	out, err := editClaude(data, claudeEnv(server, key))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	// The file now holds the key: only its owner may read it.
	return writeFile(path, out, mode&^0o077)
}

func undoClaude(path string) error {
	saved, err := os.ReadFile(statePath(path))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: weir connect changed nothing here", path)
	}
	if err != nil {
		return err
	}
	var state claudeState
	if err := json.Unmarshal(saved, &state); err != nil {
		return fmt.Errorf("%s: %w", statePath(path), err)
	}
	data, mode, err := readFile(path)
	if err != nil {
		return err
	}
	var sets []member
	for _, m := range claudeEnv("", "") {
		prev, ok := state.Env[m.name]
		switch {
		case !ok:
		case prev == nil:
			sets = append(sets, member{m.name, nil})
		default:
			sets = append(sets, member{m.name, mustString(*prev)})
		}
	}
	out, err := editClaude(data, sets)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := writeFile(path, out, mode); err != nil {
		return err
	}
	return os.Remove(statePath(path))
}

// member is a JSON object member to set; a nil value removes it.
type member struct {
	name  string
	value jsontext.Value
}

func mustString(s string) jsontext.Value {
	v, _ := json.Marshal(s)
	return v
}

// claudeVars reads the string variables of a settings file's env object.
func claudeVars(data []byte) (map[string]string, error) {
	out := map[string]string{}
	if len(bytes.TrimSpace(data)) == 0 {
		return out, nil
	}
	_, _, top, err := scanObject(data)
	if err != nil {
		return nil, err
	}
	sp, ok := find(top, "env")
	if !ok {
		return out, nil
	}
	envText := data[sp.valStart:sp.valEnd]
	_, _, vars, err := scanObject(envText)
	if err != nil {
		return nil, fmt.Errorf("env: %w", err)
	}
	for _, v := range vars {
		var s string
		if json.Unmarshal(envText[v.valStart:v.valEnd], &s) == nil {
			out[v.name] = s
		}
	}
	return out, nil
}

// editClaude sets variables of a settings file's env object, changing
// only the bytes of the members it sets so that the rest of the file
// keeps its formatting. An env object left empty is removed.
func editClaude(data []byte, sets []member) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}\n")
	}
	_, _, top, err := scanObject(data)
	if err != nil {
		return nil, err
	}
	topIndent, unit := "", "  "
	if len(top) > 0 {
		if ind, ok := lineIndent(data, top[0].keyStart); ok && ind != "" {
			topIndent, unit = ind, ind
		}
	}
	envText := []byte("{}")
	if sp, ok := find(top, "env"); ok {
		envText = bytes.Clone(data[sp.valStart:sp.valEnd])
	}
	for _, m := range sets {
		if envText, err = setMember(envText, m.name, m.value, topIndent, unit); err != nil {
			return nil, fmt.Errorf("env: %w", err)
		}
	}
	_, _, vars, err := scanObject(envText)
	if err != nil {
		return nil, err
	}
	if len(vars) == 0 {
		return setMember(data, "env", nil, "", unit)
	}
	return setMember(data, "env", envText, "", unit)
}

// span locates one member of a JSON object in its text.
type span struct {
	name                               string
	keyStart, keyEnd, valStart, valEnd int
}

// scanObject finds the braces and the members of the JSON object text
// holds.
func scanObject(text []byte) (open, end int, ms []span, err error) {
	dec := jsontext.NewDecoder(bytes.NewReader(text))
	tok, err := dec.ReadToken()
	if err != nil {
		return 0, 0, nil, err
	}
	if tok.Kind() != '{' {
		return 0, 0, nil, errors.New("not a JSON object")
	}
	open = int(dec.InputOffset()) - 1
	for dec.PeekKind() != '}' {
		rawName, err := dec.ReadValue()
		if err != nil {
			return 0, 0, nil, err
		}
		var sp span
		sp.keyEnd = int(dec.InputOffset())
		sp.keyStart = sp.keyEnd - len(rawName)
		if err := json.Unmarshal(rawName, &sp.name); err != nil {
			return 0, 0, nil, err
		}
		v, err := dec.ReadValue()
		if err != nil {
			return 0, 0, nil, err
		}
		sp.valEnd = int(dec.InputOffset())
		sp.valStart = sp.valEnd - len(v)
		ms = append(ms, sp)
	}
	if _, err := dec.ReadToken(); err != nil {
		return 0, 0, nil, err
	}
	return open, int(dec.InputOffset()) - 1, ms, nil
}

func find(ms []span, name string) (span, bool) {
	for _, m := range ms {
		if m.name == name {
			return m, true
		}
	}
	return span{}, false
}

// lineIndent returns the whitespace between the start of pos's line and
// pos, and false when other text precedes pos on its line.
func lineIndent(text []byte, pos int) (string, bool) {
	i := pos
	for i > 0 && (text[i-1] == ' ' || text[i-1] == '\t') {
		i--
	}
	if i > 0 && text[i-1] != '\n' {
		return "", false
	}
	return string(text[i:pos]), true
}

func splice(text []byte, from, to int, with []byte) []byte {
	out := make([]byte, 0, len(text)-(to-from)+len(with))
	out = append(out, text[:from]...)
	out = append(out, with...)
	return append(out, text[to:]...)
}

// setMember replaces, adds or, for a nil value, removes a member of the
// object text holds, touching no other bytes. base is the indentation of
// the object's own line and unit one level of indentation, for an object
// that has no member to copy the layout from.
func setMember(text []byte, name string, value jsontext.Value, base, unit string) ([]byte, error) {
	open, end, ms, err := scanObject(text)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(ms, func(s span) bool { return s.name == name })
	key := mustString(name)
	switch {
	case i >= 0 && value != nil:
		return splice(text, ms[i].valStart, ms[i].valEnd, value), nil
	case i >= 0 && len(ms) == 1:
		return splice(text, open+1, end, nil), nil
	case i >= 0 && i < len(ms)-1:
		return splice(text, ms[i].keyStart, ms[i+1].keyStart, nil), nil
	case i >= 0:
		return splice(text, ms[i-1].valEnd, ms[i].valEnd, nil), nil
	case value == nil:
		return text, nil
	case len(ms) == 0:
		inner := "\n" + base + unit + string(key) + ": " + string(value) + "\n" + base
		return splice(text, open+1, end, []byte(inner)), nil
	}
	sep := string(text[ms[0].keyEnd:ms[0].valStart])
	last := ms[len(ms)-1]
	add := ", " + string(key) + sep + string(value)
	if indent, ok := lineIndent(text, ms[0].keyStart); ok {
		add = ",\n" + indent + string(key) + sep + string(value)
	}
	return splice(text, last.valEnd, last.valEnd, []byte(add)), nil
}

// --- Codex: ~/.codex/config.toml ---

const (
	beginMark = "# >>> weir (managed by weir connect; remove with weir connect codex -undo)"
	endMark   = "# <<< weir"
	offMark   = "# weir: "
)

var (
	tableRE    = regexp.MustCompile(`^\s*\[`)
	providerRE = regexp.MustCompile(`^\s*model_provider\s*=`)
	weirRE     = regexp.MustCompile(`^\s*\[\s*model_providers\.weir\s*\]`)
)

func connectCodex(path, baseURL string) error {
	data, mode, err := readFile(path)
	if err != nil {
		return err
	}
	lines := splitLines(unmanage(string(data)))
	top := len(lines) // index of the first table header
	for i, l := range lines {
		if tableRE.MatchString(l) {
			top = i
			break
		}
	}
	for i, l := range lines {
		if weirRE.MatchString(l) {
			return fmt.Errorf("%s already has a [model_providers.weir] table that weir did not write; remove it first", path)
		}
		if i < top && providerRE.MatchString(l) {
			lines[i] = offMark + l
		}
	}
	head := []string{beginMark, `model_provider = "weir"`, endMark}
	table := []string{beginMark, "[model_providers.weir]", `name = "weir"`, "base_url = " + tomlString(baseURL),
		`env_key = "WEIR_API_KEY"`, `wire_api = "responses"`, endMark}
	out := append(head, lines...)
	if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) != "" {
		out = append(out, "")
	}
	out = append(out, table...)
	return writeFile(path, []byte(strings.Join(out, "\n")+"\n"), mode)
}

func undoCodex(path string) error {
	data, mode, err := readFile(path)
	if err != nil {
		return err
	}
	s := string(data)
	if !strings.Contains(s, beginMark) && !strings.Contains(s, offMark) {
		return fmt.Errorf("%s: weir connect changed nothing here", path)
	}
	out := unmanage(s)
	if strings.TrimSpace(out) == "" {
		out = ""
	}
	return writeFile(path, []byte(out), mode)
}

// unmanage removes weir's blocks and restores the lines it turned off.
func unmanage(s string) string {
	if s == "" {
		return ""
	}
	var out []string
	inside := false
	for _, l := range splitLines(s) {
		switch {
		case strings.HasPrefix(l, "# >>> weir"):
			inside = true
		case inside && l == endMark:
			inside = false
		case inside:
		case strings.HasPrefix(l, offMark):
			out = append(out, strings.TrimPrefix(l, offMark))
		default:
			out = append(out, l)
		}
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

func splitLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func tomlString(s string) string {
	b, _ := json.Marshal(s) // a JSON string is a TOML basic string here
	return string(b)
}

// --- files ---

// readFile reads a file, empty when it does not exist, and its mode.
func readFile(path string) ([]byte, fs.FileMode, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0o600, nil
	}
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	return data, info.Mode().Perm(), nil
}

// writeFile replaces a file at once.
func writeFile(path string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	// On disk before the rename, so that a crash leaves the old file or
	// the whole new one.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
