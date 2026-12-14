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

// Never inherit gateway keys, API keys, custom provider URL overrides,
// NODE_OPTIONS or database credentials in model processes.
func environment() []string {
	var env []string
	for _, k := range []string{"HOME", "PATH", "USER", "LANG", "TMPDIR", "SystemRoot", "LOCALAPPDATA", "APPDATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func worker(ctx context.Context, mode, file, method string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", subscriptionsJS+"\n"+usageJS+"\n"+runtimeJS, "--", mode, file, method)
	cmd.Env = environment()
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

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
