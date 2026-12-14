package personal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/port/cli"
)

const defaultProfile = "default"

var validProfile = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

// Profiles are local aliases. They never contain credentials or CLI arguments.
func splitProfile(ref string) (string, string, error) {
	id, name := ref, defaultProfile
	if i := strings.LastIndexByte(ref, ':'); i >= len(filepath.VolumeName(ref)) {
		id, name = ref[:i], ref[i+1:]
	}
	if id == "" || !validProfile.MatchString(name) {
		return "", "", fmt.Errorf("%w: expected provider:profile (lowercase letters, numbers, _ or -)", cli.ErrUsage)
	}
	return id, name, nil
}

func profilesDir(home, id string) string { return filepath.Join(home, ".weir", "accounts", id) }

func (p *plugin) env() []string {
	env := environment()
	if p.profile != defaultProfile {
		if p.file == "codex" || p.file == "claude" {
			key := "CODEX_HOME"
			if p.file == "claude" {
				key = "CLAUDE_CONFIG_DIR"
			}
			env = slices.DeleteFunc(env, func(s string) bool { return strings.HasPrefix(s, key+"=") })
			env = append(env, key+"="+filepath.Join(profilesDir(p.home, p.file), p.profile))
		} else {
			env = append(env, "WEIR_PROFILE="+p.profile)
		}
	}
	return env
}

func account(home, ref string) (*plugin, error) {
	file, name, err := splitProfile(ref)
	if err != nil {
		return nil, err
	}
	if file != "codex" && file != "claude" {
		file, err = filepath.Abs(file)
		if err != nil {
			return nil, err
		}
	}
	p := newPlugin(file, "openai")
	p.home, p.profile = home, name
	return p, nil
}

func listAccounts(env cli.Env) error {
	for _, id := range []string{"codex", "claude"} {
		fmt.Fprintln(env.Stdout, id+":default")
		dirs, err := os.ReadDir(profilesDir(env.Home, id))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, d := range dirs {
			if d.IsDir() && validProfile.MatchString(d.Name()) && d.Name() != defaultProfile {
				fmt.Fprintln(env.Stdout, id+":"+d.Name())
			}
		}
	}
	files, err := os.ReadDir(filepath.Join(env.Home, ".weir", "plugins"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, f := range files {
		if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".json") {
			id, name, ok := strings.Cut(strings.TrimSuffix(f.Name(), ".json"), ".")
			if !ok {
				name = defaultProfile
			}
			if validProfile.MatchString(name) {
				fmt.Fprintln(env.Stdout, id+":"+name)
			}
		}
	}
	return nil
}

// Auth delegates sign-in and token storage to the CLI or plugin. Creating
// a profile does not make it eligible for requests until explicitly mounted.
func Auth(ctx context.Context, args []string, env cli.Env) error {
	if len(args) == 1 && args[0] == "list" {
		return listAccounts(env)
	}
	if len(args) > 0 && args[0] == "usage" {
		return usage(ctx, args[1:], env)
	}
	if len(args) < 2 || len(args) > 3 || (args[0] != "login" && args[0] != "status") {
		return fmt.Errorf("%w: weir auth list | usage [REF ...] | login|status REF [method-index], REF is codex, claude or FILE.mjs with optional :profile", cli.ErrUsage)
	}
	action := args[0]
	p, err := account(env.Home, args[1])
	if err != nil {
		return err
	}
	builtin := p.file == "codex" || p.file == "claude"
	if len(args) == 3 && (action != "login" || builtin) {
		return fmt.Errorf("%w: method-index only applies to plugin login", cli.ErrUsage)
	}
	if builtin && p.profile != defaultProfile {
		dir := filepath.Join(profilesDir(env.Home, p.file), p.profile)
		if action == "login" {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
		}
		if err := p.checkProfile(); err != nil {
			return err
		}
	}
	var cmd *exec.Cmd
	switch p.file {
	case "codex":
		flags := []string{"login"}
		if action == "status" {
			flags = append(flags, "status")
		}
		cmd = exec.CommandContext(ctx, "codex", flags...)
	case "claude":
		flags := []string{"auth", action}
		if action == "login" {
			flags = append(flags, "--claudeai")
		} else {
			flags = append(flags, "--text")
		}
		cmd = exec.CommandContext(ctx, "claude", flags...)
	default:
		method := "0"
		if len(args) == 3 {
			method = args[2]
		}
		cmd = worker(ctx, action, p.file, method)
	}
	cmd.Env = p.env()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = env.Stdin, env.Stdout, env.Stderr
	return cmd.Run()
}

func (p *plugin) checkProfile() error {
	if p.profile == defaultProfile || (p.file != "codex" && p.file != "claude") {
		return nil
	}
	info, err := os.Lstat(filepath.Join(profilesDir(p.home, p.file), p.profile))
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("expected a private profile directory (0700), run weir auth login %s:%s", p.file, p.profile)
	}
	return nil
}

func pools(home string, plugins map[string]*plugin, refs []string) (map[string][]*plugin, error) {
	out := map[string][]*plugin{}
	seen := map[string]bool{}
	for _, ref := range refs {
		id, name, err := splitProfile(ref)
		if err != nil {
			return nil, err
		}
		base := plugins[id]
		if base == nil {
			return nil, fmt.Errorf("unknown account provider %q", id)
		}
		key := id + ":" + name
		if seen[key] {
			return nil, fmt.Errorf("duplicate account %q", key)
		}
		seen[key] = true
		p := newPlugin(base.file, base.dialect)
		p.home, p.profile = home, name
		if err := p.checkProfile(); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	for id, p := range plugins {
		if len(out[id]) == 0 {
			out[id] = []*plugin{p}
		}
	}
	return out, nil
}
