package integration

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	anthropicoption "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

	weir "github.com/luminyra/weir/sdk/go"
)

// gateway stands in for weir. It refuses the first request with a 503, which
// both SDKs try again.
type gateway struct {
	*httptest.Server
	mu     sync.Mutex
	traces []string
}

func newGateway(t *testing.T) *gateway {
	g := &gateway{}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		trace := strings.Split(r.Header.Get("Traceparent"), "-")[1]
		g.mu.Lock()
		g.traces = append(g.traces, trace)
		first := len(g.traces) == 1
		g.mu.Unlock()
		w.Header().Set(weir.TraceHeader, trace)
		w.Header().Set("Retry-After-Ms", "1")
		switch stream := strings.Contains(string(body), `"stream":true`); {
		case first:
			w.WriteHeader(503)
		case strings.HasSuffix(r.URL.Path, "/chat/completions") && stream:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hello"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/messages"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"1","type":"message","role":"assistant","content":[{"type":"text","text":"hello"}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

// usersTrace is what an app that passes its users' headers on would send.
const usersTrace = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func TestOpenAI(t *testing.T) {
	for _, stream := range []bool{false, true} {
		g := newGateway(t)
		c := openai.NewClient(option.WithBaseURL(g.URL+"/v1"), option.WithAPIKey("weir_key"), option.WithHeader("traceparent", usersTrace),
			option.WithHTTPClient(&http.Client{Transport: &weir.Transport{}}))
		check(t, g, func(ctx context.Context) (string, error) {
			in := openai.ChatCompletionNewParams{Model: "fast", Messages: []openai.ChatCompletionMessageParamUnion{openai.UserMessage("Hi")}}
			if !stream {
				out, err := c.Chat.Completions.New(ctx, in)
				if err != nil {
					return "", err
				}
				return out.Choices[0].Message.Content, nil
			}
			var text string
			s := c.Chat.Completions.NewStreaming(ctx, in)
			for s.Next() {
				text += s.Current().Choices[0].Delta.Content
			}
			return text, s.Err()
		})
	}
}

func TestAnthropic(t *testing.T) {
	g := newGateway(t)
	c := anthropic.NewClient(anthropicoption.WithBaseURL(g.URL), anthropicoption.WithAPIKey("weir_key"), anthropicoption.WithHeader("traceparent", usersTrace),
		anthropicoption.WithHTTPClient(&http.Client{Transport: &weir.Transport{}}))
	check(t, g, func(ctx context.Context) (string, error) {
		out, err := c.Messages.New(ctx, anthropic.MessageNewParams{Model: "sonnet", MaxTokens: 10,
			Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock("Hi"))}})
		if err != nil {
			return "", err
		}
		return out.Content[0].Text, nil
	})
}

// check makes a call that the SDK has to try twice, and wants both tries
// under the app's trace.
func check(t *testing.T, g *gateway, call func(context.Context) (string, error)) {
	t.Helper()
	trace := weir.NewTrace()
	text, err := call(weir.WithTrace(t.Context(), trace))
	if err != nil || text != "hello" {
		t.Fatalf("%q, %v", text, err)
	}
	if len(g.traces) != 2 || g.traces[0] != trace.ID() || g.traces[1] != trace.ID() || trace.ID() != trace.Sent() {
		t.Errorf("the tries were under %q, not %s", g.traces, trace.ID())
	}
	if _, err := call(t.Context()); !errors.Is(err, weir.ErrNoTrace) || len(g.traces) != 2 {
		t.Errorf("a call without a trace: %v, %d sent", err, len(g.traces))
	}
}
