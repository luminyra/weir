package personal

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"uuid"
)

//go:embed worker.mjs
var runtimeJS string

//go:embed usage.mjs
var usageJS string

//go:embed subscriptions.mjs
var subscriptionsJS string

// inherited is the environment that model processes see. Never inherit
// gateway keys, API keys, custom provider URL overrides, NODE_OPTIONS or
// database credentials in model processes.
var inherited = []string{
	"HOME", "PATH", "USER", "LANG", "TMPDIR", "SystemRoot", "LOCALAPPDATA", "APPDATA",
	"CODEX_HOME", "CLAUDE_CONFIG_DIR",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS",
}

// environment returns the inherited variables that are set.
func environment() []string {
	var env []string
	for _, k := range inherited {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// worker returns the Node process that runs mode for the CLI or plugin
// file. Cancelling ctx interrupts it and gives it time to clean up.
func worker(ctx context.Context, mode, file, method string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", subscriptionsJS+"\n"+usageJS+"\n"+runtimeJS, "--", mode, file, method)
	cmd.Env = environment()
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

// plugin is the worker of one profile of a CLI or OpenCode plugin. Its
// slot admits one request at a time.
type plugin struct {
	file, dialect string
	home, profile string
	slot          chan struct{}
	ids           map[string]uuid.UUID
}

func newPlugin(file, dialect string) *plugin {
	return &plugin{file: file, dialect: dialect, profile: defaultProfile, slot: make(chan struct{}, 1)}
}

// Only the serialized snapshot builder accesses ids. Reuse provider
// identities so existing accounts retain their quota across pool edits.
func (p *plugin) providerID(model string) uuid.UUID {
	if p.ids == nil {
		p.ids = make(map[string]uuid.UUID)
	}
	if id, ok := p.ids[model]; ok {
		return id
	}
	id := uuid.NewV7()
	p.ids[model] = id
	return id
}

// Plugins are the providers that a pool may mount, by provider ID: the
// Codex and Claude Code CLIs and the trusted OpenCode plugins.
type Plugins map[string]*plugin

// LoadPlugins returns the built-in providers and the OpenCode provider
// modules in files, which only the local operator names.
func LoadPlugins(ctx context.Context, files []string) (Plugins, error) {
	plugins := Plugins{"codex": newPlugin("codex", "openai"), "claude": newPlugin("claude", "openai")}
	for _, file := range files {
		id, p, err := inspect(ctx, file)
		if err != nil {
			return nil, err
		}
		if plugins[id] != nil {
			return nil, fmt.Errorf("duplicate plugin %q", id)
		}
		plugins[id] = p
	}
	return plugins, nil
}

// CheckNode fails unless Node.js 22 or newer, which runs the workers, is
// on the PATH.
func CheckNode(ctx context.Context) error {
	node := exec.CommandContext(ctx, "node", "-e", "process.exit(parseInt(process.versions.node) >= 22 ? 0 : 1)")
	node.Env = environment()
	if err := node.Run(); err != nil {
		return errors.New("weir personal requires Node.js 22 or newer")
	}
	return nil
}

// inspect reads the provider ID and dialect of the OpenCode module file.
func inspect(ctx context.Context, file string) (string, *plugin, error) {
	path, err := filepath.Abs(file)
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := worker(ctx, "metadata", path, "").Output()
	var meta struct {
		ID      string `json:"id"`
		Dialect string `json:"dialect"`
	}
	if err != nil || json.Unmarshal(data, &meta) != nil || meta.ID == "" {
		return "", nil, fmt.Errorf("cannot load OpenCode auth provider %s (expected auth.provider and auth.loader)", file)
	}
	return meta.ID, newPlugin(path, meta.Dialect), nil
}

// checkLogin fails unless the profile has an active subscription login.
func (p *plugin) checkLogin(ctx context.Context) error {
	if err := p.checkProfile(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := worker(ctx, "check", p.file, "")
	cmd.Env = p.env()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("no active subscription login, run weir auth login %s:%s", p.file, p.profile)
	}
	return nil
}

// transport reaches the mounted workers by provider name.
type transport map[string]*plugin

// One request per account at a time, including the response body. This
// also serializes rotating OAuth refresh tokens in third-party loaders.
func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	p := t[strings.TrimSuffix(req.URL.Hostname(), ".invalid")]
	if p == nil || req.Method != "POST" {
		return nil, errors.New("unknown personal provider")
	}
	select {
	case p.slot <- struct{}{}:
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
	release := func() { <-p.slot }
	data, err := io.ReadAll(req.Body)
	if err != nil {
		release()
		return nil, err
	}
	h := map[string]string{}
	for k := range req.Header {
		h[k] = req.Header.Get(k)
	}
	input, err := json.Marshal(map[string]any{"path": req.URL.RequestURI(), "headers": h, "body": string(data)})
	if err != nil {
		release()
		return nil, err
	}
	ctx, cancel := context.WithCancel(req.Context())
	cmd := worker(ctx, "fetch", p.file, "")
	cmd.Env = p.env()
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		release()
		return nil, err
	}
	reader := bufio.NewReaderSize(out, 8192)
	body := &pluginBody{reader: reader, cancel: cancel, finish: sync.OnceValue(func() error {
		defer cancel()
		defer release()
		return cmd.Wait()
	})}
	// A single bounded status line precedes the raw response stream.
	line, err := reader.ReadSlice('\n')
	var meta struct {
		Status int    `json:"status"`
		Retry  string `json:"retry"`
	}
	if err != nil || json.Unmarshal(line, &meta) != nil || meta.Status < 200 || meta.Status > 599 {
		_ = body.Close()
		return nil, errors.New("provider worker failed before responding")
	}
	header := http.Header{}
	if meta.Retry != "" && !strings.ContainsAny(meta.Retry, "\r\n") {
		header.Set("Retry-After", meta.Retry)
	}
	return &http.Response{StatusCode: meta.Status, Header: header, Body: body, ContentLength: -1, Request: req}, nil
}

type pluginBody struct {
	reader io.Reader
	cancel context.CancelFunc
	finish func() error
}

// A worker can fail after its status line, especially during SSE. Never
// report a clean EOF in the middle of an interrupted provider response.
func (b *pluginBody) Read(buf []byte) (int, error) {
	n, err := b.reader.Read(buf)
	if err == io.EOF && b.finish() != nil {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (b *pluginBody) Close() error {
	b.cancel()
	_ = b.finish()
	return nil
}
