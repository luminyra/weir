package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const claudeSettings = `{
    "model": "opus",
    "env": {
        "DISABLE_TELEMETRY": "1",
        "ANTHROPIC_API_KEY": "sk-ant-mine"
    },
    "permissions": {
        "allow": ["Bash(ls)"]
    }
}
`

func TestConnectClaudeCode(t *testing.T) {
	env, out, _ := testEnv(t, map[string]string{"WEIR_SERVER": "https://weir.example.com/", "WEIR_KEY": "weir_a_b"})
	path := filepath.Join(env.Home, ".claude", "settings.json")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte(claudeSettings), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Connect(t.Context(), []string{"claude-code"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	for _, want := range []string{`"ANTHROPIC_BASE_URL": "https://weir.example.com"`, `"ANTHROPIC_AUTH_TOKEN": "weir_a_b"`, `"DISABLE_TELEMETRY": "1"`, "\n    \"model\": \"opus\""} {
		if !strings.Contains(s, want) {
			t.Errorf("settings lack %s:\n%s", want, s)
		}
	}
	if strings.Contains(s, "sk-ant-mine") {
		t.Errorf("the old API key stays and would win:\n%s", s)
	}
	if strings.Index(s, `"model"`) > strings.Index(s, `"env"`) || strings.Index(s, `"env"`) > strings.Index(s, `"permissions"`) {
		t.Errorf("member order changed:\n%s", s)
	}
	// The file holds the key now: others may no longer read it.
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	if !strings.Contains(out.String(), "now uses weir") {
		t.Errorf("output %q", out.String())
	}
	// Connecting twice keeps the original for undo.
	if err := Connect(t.Context(), []string{"claude-code", "-key", "weir_c_d"}, env); err != nil {
		t.Fatal(err)
	}
	if err := Connect(t.Context(), []string{"claude-code", "-undo"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != claudeSettings {
		t.Errorf("undo did not restore the file:\n%s", data)
	}
	if _, err := os.Stat(path + ".weir-undo.json"); !errors.Is(err, os.ErrNotExist) {
		t.Error("state file left behind")
	}
	if err := Connect(t.Context(), []string{"claude-code", "-undo"}, env); err == nil {
		t.Error("second undo accepted")
	}
}

func TestConnectClaudeCodeNewFile(t *testing.T) {
	env, _, _ := testEnv(t, map[string]string{"WEIR_KEY": "weir_a_b"})
	path := filepath.Join(env.Home, "custom.json")
	if err := Connect(t.Context(), []string{"claude", "-file", path}, env); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"ANTHROPIC_BASE_URL": "http://localhost:8080"`) {
		t.Errorf("new settings:\n%s", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	if err := Connect(t.Context(), []string{"claude", "-file", path, "-undo"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if strings.TrimSpace(string(data)) != "{}" {
		t.Errorf("after undo:\n%s", data)
	}
}

func TestConnectClaudeCodeErrors(t *testing.T) {
	env, _, _ := testEnv(t, nil)
	if err := Connect(t.Context(), []string{"claude-code"}, env); !errors.Is(err, ErrUsage) {
		t.Errorf("no key: %v", err)
	}
	path := filepath.Join(env.Home, "bad.json")
	_ = os.WriteFile(path, []byte(`[1,2]`), 0o600)
	if err := Connect(t.Context(), []string{"claude-code", "-key", "k", "-file", path}, env); err == nil {
		t.Error("array accepted")
	}
	_ = os.WriteFile(path, []byte(`{"env":[1]}`), 0o600)
	if err := Connect(t.Context(), []string{"claude-code", "-key", "k", "-file", path}, env); err == nil {
		t.Error("env array accepted")
	}
	_ = os.WriteFile(path, []byte(`{"env":{}}`), 0o600)
	_ = os.WriteFile(path+".weir-undo.json", []byte(`nope`), 0o600)
	if err := Connect(t.Context(), []string{"claude-code", "-undo", "-file", path}, env); err == nil {
		t.Error("bad state accepted by undo")
	}
	for _, args := range [][]string{nil, {"-x"}, {"vim"}, {"codex", "-bogus"}} {
		if err := Connect(t.Context(), args, env); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

const codexConfig = `# my codex settings
model = "gpt-5"
model_provider = "openai"

[profiles.fast]
model = "gpt-5-mini"
`

func TestConnectCodex(t *testing.T) {
	env, out, _ := testEnv(t, map[string]string{"WEIR_SERVER": "https://weir.example.com", "WEIR_KEY": "weir_a_b"})
	path := filepath.Join(env.Home, ".codex", "config.toml")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte(codexConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Connect(t.Context(), []string{"codex"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	s := string(data)
	for _, want := range []string{`model_provider = "weir"`, "[model_providers.weir]", `base_url = "https://weir.example.com/v1"`,
		`env_key = "WEIR_API_KEY"`, `wire_api = "responses"`, `# weir: model_provider = "openai"`, "[profiles.fast]", "# my codex settings"} {
		if !strings.Contains(s, want) {
			t.Errorf("config lacks %s:\n%s", want, s)
		}
	}
	if strings.Index(s, `model_provider = "weir"`) > strings.Index(s, "[profiles.fast]") {
		t.Errorf("model_provider is not top level:\n%s", s)
	}
	if !strings.Contains(out.String(), "export WEIR_API_KEY=weir_a_b") {
		t.Errorf("output %q", out.String())
	}
	// Connecting again replaces weir's blocks instead of adding more.
	if err := Connect(t.Context(), []string{"codex", "-server", "http://other:8080"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if strings.Count(string(data), "[model_providers.weir]") != 1 || !strings.Contains(string(data), "http://other:8080/v1") {
		t.Errorf("second connect:\n%s", data)
	}
	if err := Connect(t.Context(), []string{"codex", "-undo"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != codexConfig {
		t.Errorf("undo:\n%q\nwant\n%q", data, codexConfig)
	}
	if err := Connect(t.Context(), []string{"codex", "-undo"}, env); err == nil {
		t.Error("second undo accepted")
	}
}

func TestConnectCodexEdges(t *testing.T) {
	env, out, _ := testEnv(t, nil)
	path := filepath.Join(env.Home, "c.toml")
	if err := Connect(t.Context(), []string{"codex", "-file", path}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "<your weir key>") {
		t.Errorf("output %q", out.String())
	}
	if err := Connect(t.Context(), []string{"codex", "-file", path, "-undo"}, env); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); len(data) != 0 {
		t.Errorf("after undo %q", data)
	}
	_ = os.WriteFile(path, []byte("[model_providers.weir]\nbase_url = \"x\"\n"), 0o600)
	if err := Connect(t.Context(), []string{"codex", "-file", path}, env); err == nil {
		t.Error("foreign weir table accepted")
	}
	if err := Connect(t.Context(), []string{"codex", "-file", filepath.Join(env.Home, "none.toml"), "-undo"}, env); err == nil {
		t.Error("undo of nothing accepted")
	}
	dir := filepath.Join(env.Home, "dir.toml")
	_ = os.Mkdir(dir, 0o700)
	if err := Connect(t.Context(), []string{"codex", "-file", dir}, env); err == nil {
		t.Error("directory accepted")
	}
}

func TestConnectClaudeCodeCompact(t *testing.T) {
	env, _, _ := testEnv(t, map[string]string{"WEIR_KEY": "k"})
	path := filepath.Join(env.Home, "s.json")
	const compact = `{"env":{"A":"1"},"x":[1, 2]}` + "\n"
	_ = os.WriteFile(path, []byte(compact), 0o600)
	if err := Connect(t.Context(), []string{"claude-code", "-file", path}, env); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if want := `{"env":{"A":"1", "ANTHROPIC_BASE_URL":"http://localhost:8080", "ANTHROPIC_AUTH_TOKEN":"k"},"x":[1, 2]}` + "\n"; string(data) != want {
		t.Errorf("compact edit:\n%s\nwant\n%s", data, want)
	}
	if err := Connect(t.Context(), []string{"claude-code", "-file", path, "-undo"}, env); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != compact {
		t.Errorf("compact undo:\n%s", data)
	}
	// No env object: one is added, and removed again.
	const bare = "{\n\t\"model\": \"opus\"\n}\n"
	_ = os.WriteFile(path, []byte(bare), 0o600)
	if err := Connect(t.Context(), []string{"claude-code", "-file", path}, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), "\t\"env\": {\n\t\t\"ANTHROPIC_BASE_URL\"") {
		t.Errorf("added env:\n%s", data)
	}
	if err := Connect(t.Context(), []string{"claude-code", "-file", path, "-undo"}, env); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != bare {
		t.Errorf("bare undo:\n%q", data)
	}
}
