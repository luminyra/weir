package gateway

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// modesEnv is a gateway whose one route leads to a shared key, to Codex and
// to the ChatGPT and Claude accounts that two members linked. It records
// where each request went and with which credential.
type modesEnv struct {
	*env
	mu     sync.Mutex
	sent   []string // host, path and credential
	leaked []string // headers that no upstream may see
	fail   int      // the status upstreams answer with, 200 when zero
}

const modesModel = "claude-sonnet-4-5"

func newModesEnv(t *testing.T, configure ...func(*Options)) *modesEnv {
	mine, theirs := uuid.NewV4(), uuid.NewV4()
	owners := map[uuid.UUID]string{}
	token := func(vendor string) func(context.Context, uuid.UUID, uuid.UUID) (string, error) {
		return func(_ context.Context, id, owner uuid.UUID) (string, error) {
			if owners[id] != owner.String() {
				return "", errors.New("not this member's credential")
			}
			return vendor + "-token-of-" + map[uuid.UUID]string{mine: "alice", theirs: "bob"}[id], nil
		}
	}
	m := &modesEnv{}
	target := func(provider string, priority int) routing.Target {
		return routing.Target{Provider: provider, Model: modesModel, Priority: priority}
	}
	rt := newRoute(modesModel, routing.StrategyPriority, target("linked-chatgpt", 50), target("linked-claude", 40), target("codex", 30), target("shared", 20), target("shared-openai", 10))
	rt.Rewrite = []rewrite.Rule{{Headers: map[string]string{"X-Injected": "yes", "Authorization": "Bearer injected"}}}
	key := func(secret string) []upstream.Credential {
		return []upstream.Credential{{ID: uuid.NewV4(), Label: "default", Secret: secret}}
	}
	providers := []upstream.Provider{
		{Name: "shared", Preset: "anthropic", Credentials: key("shared-anthropic")},
		{Name: "shared-openai", Preset: "openai", Credentials: key("shared-openai")},
		{Name: "codex", Preset: upstream.PresetCodex},
		{Name: "linked-chatgpt", Preset: upstream.PresetChatGPT},
		{Name: "linked-claude", Preset: upstream.PresetClaude},
	}
	m.env = newEnv(t, providers, []routing.Route{rt}, append([]func(*Options){func(o *Options) {
		o.ChatGPTToken, o.ClaudeToken = token("chatgpt"), token("claude")
	}}, configure...)...)
	owners[mine], owners[theirs] = m.member.ID.String(), uuid.NewV4().String()
	for i, preset := range map[int]string{3: upstream.PresetChatGPT, 4: upstream.PresetClaude} {
		var creds []upstream.Credential
		for _, id := range []uuid.UUID{theirs, mine} {
			owner := uuid.MustParse(owners[id])
			secret, _ := json.Marshal(upstream.OAuthGrant{Preset: preset, Owner: owner, Subject: "s", ClientID: "c", Access: "stale", Refresh: "refresh-secret"})
			creds = append(creds, upstream.Credential{ID: id, Label: map[uuid.UUID]string{mine: "alice", theirs: "bob"}[id], Secret: string(secret)})
		}
		m.data.Providers[i].Credentials = creds
	}
	client := &http.Client{Transport: codexTransport(m.answer)}
	m.gw.Apply(inference.Build(m.data, testWire, func(string) (*http.Client, error) { return client, nil }))
	return m
}

func (m *modesEnv) answer(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	defer m.mu.Unlock()
	credential := r.Header.Get("Authorization")
	if k := r.Header.Get("X-Api-Key"); k != "" {
		credential += "|" + k
	}
	m.sent = append(m.sent, r.URL.Host+r.URL.Path+" "+credential)
	for _, h := range []string{"Cookie", "X-Weir-Key", "X-Weir-Account", "X-Forwarded-For"} {
		if r.Header.Get(h) != "" {
			m.leaked = append(m.leaked, h)
		}
	}
	if strings.Contains(string(body)+r.URL.RawQuery, "refresh-secret") || strings.Contains(string(body), KeyPrefix+"_") {
		m.leaked = append(m.leaked, "a secret in the body")
	}
	if r.URL.Host != "api.anthropic.com" && r.Header.Get("X-Injected") != "" && credential != "Bearer shared-openai" {
		m.leaked = append(m.leaked, "X-Injected")
	}
	answer, contentType := `{"type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"pong"}],"usage":{"input_tokens":3,"output_tokens":1},"stop_reason":"end_turn"}`, "application/json"
	switch {
	case strings.HasSuffix(r.URL.Path, "/responses"):
		contentType = "text/event-stream"
		answer = "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"r","model":"m","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}}` + "\n\n"
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		answer = `{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`
	}
	status := http.StatusOK
	if m.fail != 0 {
		status, answer, contentType = m.fail, `{"error":{"message":"account 42 refused","type":"x"}}`, "application/json"
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(answer)), Request: r}, nil
}

// take returns what was sent since the last call.
func (m *modesEnv) take(t *testing.T) []string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.leaked) > 0 {
		t.Errorf("upstreams saw %q", m.leaked)
	}
	sent := slices.Compact(m.sent)
	m.sent, m.leaked = nil, nil
	return sent
}

const (
	sentCodex   = "chatgpt.com/backend-api/codex/responses Bearer caller-login"
	sentChatGPT = "api.openai.com/v1/responses Bearer chatgpt-token-of-alice"
	sentClaude  = "api.anthropic.com/v1/messages Bearer claude-token-of-alice"
)

type modeCase struct {
	path, body string
	want       string // the one place and credential, empty for the shared keys
}

func modeCases() []modeCase {
	messages := `{"model":"` + modesModel + `","max_tokens":32,"messages":[{"role":"user","content":"ping"}]`
	responses := `{"model":"` + modesModel + `","stream":true,"input":"ping"`
	return []modeCase{
		{codexResponsesPath, responses + `}`, sentCodex},
		{codexResponsesPath, responses + `,"tools":[{"type":"web_search"}]}`, sentCodex},
		{chatGPTResponsesPath, responses + `}`, sentChatGPT},
		{chatGPTResponsesPath, responses + `,"tools":[{"type":"web_search"}]}`, sentChatGPT},
		{claudeMessagesPath, messages + `}`, sentClaude},
		{claudeMessagesPath, messages + `,"stream":true}`, sentClaude},
		{claudeMessagesPath, messages + `,"tools":[{"type":"web_search_20250305","name":"web_search"}]}`, sentClaude},
		{"/v1/messages", messages + `}`, ""},
		{"/v1/messages", messages + `,"tools":[{"type":"web_search_20250305","name":"web_search"}]}`, ""},
		{"/v1/responses", responses + `}`, ""},
		{"/v1/chat/completions", messages + `}`, ""},
	}
}

func (m *modesEnv) headers() map[string]string {
	return map[string]string{"Cookie": "session=x", "X-Forwarded-For": "10.0.0.1"}
}

func (m *modesEnv) send(c modeCase, account string) response {
	h := m.headers()
	if account != "" {
		h["X-Weir-Account"] = account
	}
	if c.path == codexResponsesPath {
		h["X-Weir-Key"], h["Authorization"] = m.key, "Bearer caller-login"
	} else {
		h["Authorization"] = "Bearer " + m.key
	}
	return m.do(http.MethodPost, c.path, c.body, h)
}

// Each way in uses its own credential at its own vendor, whatever else the
// route leads to, and also when that vendor refuses it.
func TestEachModeUsesItsOwnCredential(t *testing.T) {
	for _, status := range []int{0, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError} {
		for _, c := range modeCases() {
			m := newModesEnv(t)
			m.fail = status
			r := m.send(c, "")
			sent := m.take(t)
			if len(sent) == 0 || (r.status == 200) != (status == 0) {
				t.Errorf("%s with upstreams at %d: %d %s, sent %q", c.path, status, r.status, r.body, sent)
			}
			for _, s := range sent {
				_, credential, _ := strings.Cut(s, " ")
				if c.want != "" && s != c.want || c.want == "" && !strings.Contains(credential, "shared-") && !strings.Contains(credential, "injected") {
					t.Errorf("%s with upstreams at %d: sent %s", c.path, status, s)
				}
			}
			provider := map[string]string{sentCodex: "codex", sentChatGPT: "linked-chatgpt", sentClaude: "linked-claude"}[c.want]
			if got := m.rec.last(t).Provider; status == 0 && got != provider && (provider != "" || !strings.HasPrefix(got, "shared")) {
				t.Errorf("%s: recorded as provider %q", c.path, got)
			}
			if c.want != "" && strings.Contains(r.body, "account 42") && c.path == codexResponsesPath {
				t.Errorf("%s: %s", c.path, r.body)
			}
		}
	}
}

// Naming another member's account, or a shared one, does not reach it from
// the linked ways in.
func TestLinkedModesRefuseOtherAccounts(t *testing.T) {
	m := newModesEnv(t)
	for _, c := range modeCases() {
		if c.want == "" || c.path == codexResponsesPath {
			continue
		}
		provider := "linked-chatgpt"
		if c.path == claudeMessagesPath {
			provider = "linked-claude"
		}
		if r := m.send(c, provider+":alice"); r.status != 200 {
			t.Errorf("%s with the own account: %d %s", c.path, r.status, r.body)
		}
		if sent := m.take(t); !slices.Equal(sent, []string{c.want}) {
			t.Errorf("%s with the own account: sent %q", c.path, sent)
		}
		for _, account := range []string{provider + ":bob", "shared:default", "nobody:x"} {
			if r := m.send(c, account); r.status != 400 {
				t.Errorf("%s as %s: %d %s", c.path, account, r.status, r.body)
			}
			if sent := m.take(t); len(sent) != 0 {
				t.Errorf("%s as %s: sent %q", c.path, account, sent)
			}
		}
	}
}

// Without its token source a linked way in is off, before anything else is
// decided, and a token that cannot be had sends nothing.
func TestLinkedModesOff(t *testing.T) {
	off := newModesEnv(t, func(o *Options) { o.ChatGPTToken, o.ClaudeToken = nil, nil })
	failing := newModesEnv(t, func(o *Options) {
		no := func(context.Context, uuid.UUID, uuid.UUID) (string, error) { return "", errors.New("vault down") }
		o.ChatGPTToken, o.ClaudeToken = no, no
	})
	for _, c := range modeCases() {
		if c.want == "" || c.path == codexResponsesPath {
			continue
		}
		if r := off.send(c, ""); r.status != 404 || r.header.Get("Cache-Control") != "no-store" || !strings.Contains(r.body, "is not enabled") {
			t.Errorf("%s while off: %d %s", c.path, r.status, r.body)
		}
		if r := failing.send(c, ""); r.status < 500 || strings.Contains(r.body, "vault") {
			t.Errorf("%s without a token: %d %s", c.path, r.status, r.body)
		}
	}
	for path, want := range map[string]int{chatGPTModelsPath: 404, claudeModelsPath: 404, "/v1/models": 200} {
		if r := off.do(http.MethodGet, path, "", map[string]string{"Authorization": "Bearer " + off.key}); r.status != want {
			t.Errorf("%s while off: %d", path, r.status)
		}
	}
	if sent := append(off.take(t), failing.take(t)...); len(sent) != 0 {
		t.Errorf("sent %q", sent)
	}
	// One is off without the other.
	noChatGPT := newModesEnv(t, func(o *Options) { o.ChatGPTToken = nil })
	noClaude := newModesEnv(t, func(o *Options) { o.ClaudeToken = nil })
	for _, c := range modeCases() {
		if c.want != sentChatGPT && c.want != sentClaude {
			continue
		}
		for m, off := range map[*modesEnv]string{noChatGPT: sentChatGPT, noClaude: sentClaude} {
			if r := m.send(c, ""); (r.status == 404) != (c.want == off) {
				t.Errorf("%s without the tokens of %s: %d", c.path, off, r.status)
			}
		}
	}
	// ChatGPT's plan only streams.
	m := newModesEnv(t)
	if r := m.send(modeCase{path: chatGPTResponsesPath, body: `{"model":"` + modesModel + `","input":"x"}`}, ""); r.status != 400 || !strings.Contains(r.body, "stream=true") {
		t.Errorf("without a stream: %d %s", r.status, r.body)
	}
}
