package gateway

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// endUserEnv serves a route of each kind from one upstream that answers
// any API with usage enough to log.
func endUserEnv(t *testing.T) (*env, *fake) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			openAIUpstream(w, r, body)
		case strings.HasSuffix(r.URL.Path, "/messages"):
			anthropicUpstream(w, r, body)
		default:
			writeBody(w, 200, `{"id":"x","object":"response","status":"completed","model":"up-model","output":[],"data":[],"text":"hi","usage":{"input_tokens":3,"output_tokens":1,"prompt_tokens":3,"total_tokens":4}}`)
		}
	})
	base := up.srv.URL + "/v1"
	target := routing.Target{Provider: "p", Model: "up-model"}
	routes := []routing.Route{newRoute("chat", routing.StrategyPriority, target), newRoute("claude", routing.StrategyPriority, routing.Target{Provider: "a", Model: "up-model"}),
		newRoute("responses", routing.StrategyPriority, routing.Target{Provider: "r", Model: "up-model"})}
	for _, kind := range []string{routing.KindEmbedding, routing.KindRerank, routing.KindTranscription, routing.KindSpeech, routing.KindImage} {
		rt := newRoute(kind, routing.StrategyPriority, target)
		rt.Kind = kind
		routes = append(routes, rt)
	}
	e := newEnv(t, []upstream.Provider{
		newProvider("p", "", map[string]string{upstream.DialectOpenAI: base, upstream.EndpointRerank: base, upstream.EndpointDecisions: base}),
		newProvider("a", "", map[string]string{upstream.DialectAnthropic: up.srv.URL}),
		newProvider("r", "", map[string]string{upstream.DialectResponses: base}),
	}, routes)
	return e, up
}

// ownKey makes the environment's key the application's own.
func (e *env) ownKey() {
	e.keyRec.EndUsers = true
	e.setKey(e.keyRec)
}

func TestEndUserOnEveryAPI(t *testing.T) {
	e, up := endUserEnv(t)
	e.ownKey()
	wavType, wavBody := form(wav(time.Second), "model", routing.KindTranscription, "user", "field")
	imageType, imageBody := form([]byte("png"), "model", routing.KindImage, "prompt", "x", "user", "field")
	for _, c := range []struct{ path, contentType, body, field string }{
		{"/v1/chat/completions", "", `{"model":"chat","user":"field","messages":[{"role":"user","content":"hi"}]}`, "field"},
		{"/v1/responses", "", `{"model":"responses","input":"hi","safety_identifier":"field"}`, "field"},
		{"/v1/messages", "", `{"model":"claude","max_tokens":9,"metadata":{"user_id":"field"},"messages":[{"role":"user","content":"hi"}]}`, "field"},
		{"/v1beta/models/chat:generateContent", "", geminiBody, ""},
		{"/v1/embeddings", "", `{"model":"embedding","input":"hi","user":"field"}`, "field"},
		{"/v1/rerank", "", `{"model":"rerank","query":"q","documents":["d"],"user":"field"}`, "field"},
		{"/v1/decisions", "", `{"model":"chat","input":"hi","safety_identifier":"field"}`, "field"},
		{"/v1/audio/speech", "", `{"model":"speech","input":"hi","voice":"v","user":"field"}`, "field"},
		{"/v1/images/generations", "", `{"model":"image","prompt":"x","user":"field"}`, "field"},
		{"/v1/audio/transcriptions", wavType, string(wavBody), "field"},
		{"/v1/images/edits", imageType, string(imageBody), "field"},
	} {
		for _, named := range []string{"", "u-1"} {
			h := map[string]string{"Authorization": "Bearer " + e.key}
			if c.contentType != "" {
				h["Content-Type"] = c.contentType
			}
			want := c.field
			if named != "" {
				h[EndUserHeader], h[ResourceHeader], h["X-Session-Id"], want = named, "r-1", "s-1", named
			}
			if r := e.do(http.MethodPost, c.path, c.body, h); r.status != 200 {
				t.Errorf("%s: %d %s", c.path, r.status, r.body)
				continue
			}
			if got := e.rec.last(t).EndUser; got != want {
				t.Errorf("%s with header %q: end user %q, want %q", c.path, named, got, want)
			}
			// The header stays here, the field goes where it went before.
			req, _ := up.request()
			if rec := e.rec.last(t); named != "" && (rec.Resource != "r-1" || rec.Session != "s-1") {
				t.Errorf("%s: resource %q, session %q", c.path, rec.Resource, rec.Session)
			}
			if req.Header.Get(EndUserHeader) != "" || req.Header.Get(ResourceHeader) != "" {
				t.Errorf("%s: the upstream got the header", c.path)
			}
			if sent := string(up.body); strings.Contains(sent, "u-1") || strings.Contains(sent, "field") != (c.field != "") {
				t.Errorf("%s: the upstream got %s", c.path, sent)
			}
		}
	}
}

func TestEndUserFields(t *testing.T) {
	e, _ := endUserEnv(t)
	e.ownKey()
	long := strings.Repeat("x", 129)
	for members, want := range map[string]string{
		`"safety_identifier":"s","user":"u"`:           "s",
		`"safety_identifier":"not one","user":"u"`:     "u",
		`"safety_identifier":7,"user":"u"`:             "u",
		`"user":"` + long + `"`:                        "",
		`"user":"` + long[:128] + `"`:                  long[:128],
		`"user":""`:                                    "",
		`"user":"张三"`:                                  "",
		`"user":null,"metadata":{"user_id":"another"}`: "",
	} {
		if r := e.post("/v1/chat/completions", `{"model":"chat",`+members+`,"messages":[{"role":"user","content":"hi"}]}`); r.status != 200 {
			t.Errorf("%s: %d %s", members, r.status, r.body)
		}
		if got := e.rec.last(t).EndUser; got != want {
			t.Errorf("%s: end user %q, want %q", members, got, want)
		}
	}
	for _, metadata := range []string{`null`, `7`, `{"user_id":{"a":1}}`, `{}`} {
		if r := e.post("/v1/messages", `{"model":"claude","max_tokens":9,"metadata":`+metadata+`,"messages":[{"role":"user","content":"hi"}]}`); r.status == 500 {
			t.Errorf("metadata %s: %d %s", metadata, r.status, r.body)
		}
		if got := e.rec.last(t).EndUser; got != "" {
			t.Errorf("metadata %s: end user %q", metadata, got)
		}
	}
}

func TestEndUserHeaderIsChecked(t *testing.T) {
	e, up := endUserEnv(t)
	e.ownKey()
	for _, bad := range []string{"", "a b", strings.Repeat("x", 129), "é"} {
		r := e.do(http.MethodPost, "/v1/messages", `{"model":"claude","max_tokens":9,"metadata":{"user_id":"field"},"messages":[{"role":"user","content":"hi"}]}`,
			map[string]string{"Authorization": "Bearer " + e.key, EndUserHeader: bad})
		if r.status != 400 || dig(r.json, "type") != "error" || !strings.Contains(r.body, EndUserHeader) {
			t.Errorf("%q: %d %s", bad, r.status, r.body)
		}
		if rec := e.rec.last(t); rec.Status != 400 || rec.EndUser != "" {
			t.Errorf("%q: recorded %+v", bad, rec)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/embeddings", strings.NewReader(`{"model":"embedding","input":"hi"}`))
	req.Header = http.Header{"Authorization": {"Bearer " + e.key}, EndUserHeader: {"a", "b"}}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("two headers: %d", resp.StatusCode)
	}
	for _, headers := range []map[string]string{
		{ResourceHeader: "r-1"}, {EndUserHeader: "u-1", ResourceHeader: "invalid id"},
	} {
		headers["Authorization"] = "Bearer " + e.key
		r := e.do(http.MethodPost, "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"hi"}]}`, headers)
		if r.status != 400 || !strings.Contains(r.body, ResourceHeader) {
			t.Errorf("resource: %d %s", r.status, r.body)
		}
	}
	if n := up.calls.Load(); n != 0 {
		t.Errorf("%d refused requests went upstream", n)
	}
}

// A member speaks for nobody else: what their key names is ignored.
func TestMemberKeysNameNoEndUser(t *testing.T) {
	e, _ := endUserEnv(t)
	for _, header := range []string{"u-1", "not an ID"} {
		r := e.do(http.MethodPost, "/v1/chat/completions", `{"model":"chat","user":"field","messages":[{"role":"user","content":"hi"}]}`,
			map[string]string{"Authorization": "Bearer " + e.key, EndUserHeader: header, ResourceHeader: "r-1"})
		if rec := e.rec.last(t); r.status != 200 || rec.EndUser != "" || rec.Resource != "" {
			t.Errorf("header %q: %d, end user %q", header, r.status, rec.EndUser)
		}
	}
}
