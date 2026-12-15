package gateway

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"hash/crc32"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// serviceAccount returns a service account key whose token URI is a fake
// token server, which counts the tokens it grants.
func serviceAccount(t *testing.T, status int) (string, *atomic.Int32) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	var granted atomic.Int32
	tok := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if status != 200 {
			writeBody(w, status, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
			return
		}
		if !strings.Contains(string(body), "grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Ajwt-bearer") {
			writeBody(w, 400, `{"error":"unsupported_grant_type"}`)
			return
		}
		granted.Add(1)
		writeBody(w, 200, `{"access_token":"ya29.token","expires_in":3599,"token_type":"Bearer"}`)
	})
	sa, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "proj", "private_key_id": "kid1",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "weir@proj.iam.gserviceaccount.com", "token_uri": tok.srv.URL + "/token",
	})
	return string(sa), &granted
}

// vertexUpstream answers Vertex AI's Claude and Gemini methods.
func vertexUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.Header.Get("Authorization") != "Bearer ya29.token" {
		writeBody(w, 401, `{"error":{"code":401,"message":"unauthenticated","status":"UNAUTHENTICATED"}}`)
		return
	}
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/publishers/anthropic/models/count-tokens:rawPredict"):
		writeBody(w, 200, `{"input_tokens":21}`)
	case strings.Contains(p, "/publishers/anthropic/models/"):
		r.URL.Path = "/v1/messages"
		if strings.HasSuffix(p, ":streamRawPredict") != isStream(body) {
			writeBody(w, 400, `{"type":"error","error":{"type":"invalid_request_error","message":"stream mismatch"}}`)
			return
		}
		anthropicUpstream(w, r, body)
	case strings.Contains(p, "/publishers/google/models/"):
		geminiUpstream(w, r, body)
	default:
		writeBody(w, 404, `{"error":{"code":404,"message":"not found","status":"NOT_FOUND"}}`)
	}
}

func TestVertex(t *testing.T) {
	sa, granted := serviceAccount(t, 200)
	up := newFake(t, vertexUpstream)
	base := up.srv.URL + "/v1/projects/{project}/locations/{region}/publishers/"
	p := newProvider("vx", "vertex", map[string]string{"anthropic": base + "anthropic", "gemini": base + "google"})
	p.Credential = sa
	p.Options = map[string]string{"region": "us-east5"}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{
		newRoute("claude", routing.StrategyPriority, target("vx", "claude-x@20250101", 0, 0)),
		newRoute("gem", routing.StrategyPriority, target("vx", "gemini-x", 0, 0)),
	})
	anthropic := map[string]string{"X-Api-Key": e.key, "Anthropic-Version": "2023-06-01", "Anthropic-Beta": "a-1, b-2"}

	r := e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesBody, "claude"), anthropic)
	if r.status != 200 || dig(r.json, "content", 0, "text") != "hello from anthropic" {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	req, body := up.request()
	if want := "/v1/projects/proj/locations/us-east5/publishers/anthropic/models/claude-x@20250101:rawPredict"; req.URL.Path != want {
		t.Errorf("path %s, want %s", req.URL.Path, want)
	}
	if body["model"] != nil || body["anthropic_version"] != "vertex-2023-10-16" || fmt.Sprint(body["anthropic_beta"]) != "[a-1 b-2]" {
		t.Errorf("body %v", body)
	}
	if req.Header.Get("Anthropic-Version") != "" || req.Header.Get("X-Api-Key") != "" {
		t.Errorf("headers %v", req.Header)
	}
	r = e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "claude"))
	if r.status != 200 || !strings.Contains(r.body, "hello stream") {
		t.Fatalf("stream %d: %s", r.status, r.body)
	}
	if req, _ := up.request(); !strings.HasSuffix(req.URL.Path, ":streamRawPredict") {
		t.Errorf("stream path %s", req.URL.Path)
	}
	if granted.Load() != 1 {
		t.Errorf("%d tokens granted; want one, cached", granted.Load())
	}

	r = e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "claude"), anthropic)
	if r.status != 200 || dig(r.json, "input_tokens") != float64(21) || r.header.Get(CountHeader) != "upstream" {
		t.Errorf("count %d: %s", r.status, r.body)
	}
	if _, body := up.request(); body["model"] != "claude-x@20250101" || body["anthropic_version"] != nil {
		t.Errorf("count body %v", body)
	}

	r = e.do(http.MethodPost, "/v1beta/models/gem:generateContent", geminiBody, map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 200 || !strings.Contains(r.body, "hello from gemini") {
		t.Fatalf("gemini %d: %s", r.status, r.body)
	}
	if req, _ := up.request(); req.URL.Path != "/v1/projects/proj/locations/us-east5/publishers/google/models/gemini-x:generateContent" ||
		req.Header.Get("X-Goog-Api-Key") != "" {
		t.Errorf("gemini request %s %v", req.URL.Path, req.Header)
	}
	r = e.do(http.MethodPost, "/v1beta/models/gem:countTokens", geminiBody, map[string]string{"X-Goog-Api-Key": e.key})
	if r.status != 200 || dig(r.json, "totalTokens") != float64(17) {
		t.Errorf("gemini count %d: %s", r.status, r.body)
	}
	if _, body := up.request(); body["generateContentRequest"] != nil || body["contents"] == nil {
		t.Errorf("vertex gemini count body %v", body)
	}
}

func TestVertexAccessToken(t *testing.T) {
	up := newFake(t, vertexUpstream)
	base := up.srv.URL + "/v1/projects/{project}/locations/{region}/publishers/"
	p := newProvider("vx", "vertex", map[string]string{"anthropic": base + "anthropic", "gemini": base + "google"})
	p.Credential = "ya29.token"
	p.Options = map[string]string{"project": "other"}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("claude", routing.StrategyPriority, target("vx", "claude-c", 0, 0))})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "claude")); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if req, _ := up.request(); req.URL.Path != "/v1/projects/other/locations/global/publishers/anthropic/models/claude-c:rawPredict" {
		t.Errorf("path %s", req.URL.Path)
	}
}

func TestVertexRefusedKeyDisables(t *testing.T) {
	sa, _ := serviceAccount(t, 400)
	up := newFake(t, vertexUpstream)
	base := up.srv.URL + "/v1/projects/{project}/locations/{region}/publishers/"
	p := newProvider("vx", "vertex", map[string]string{"anthropic": base + "anthropic", "gemini": base + "google"})
	p.Credential = sa
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("claude", routing.StrategyPriority, target("vx", "claude-c", 0, 0))})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "claude")); r.status != 503 {
		t.Errorf("status %d: %s", r.status, r.body)
	}
	select {
	case <-e.dis.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("provider not disabled")
	}
	if up.calls.Load() != 0 {
		t.Errorf("upstream called %d times", up.calls.Load())
	}
}

// eventFrame encodes an AWS event stream message with string headers.
func eventFrame(headers [][2]string, payload []byte) []byte {
	var h bytes.Buffer
	for _, kv := range headers {
		h.WriteByte(byte(len(kv[0])))
		h.WriteString(kv[0])
		h.WriteByte(7)
		_ = binary.Write(&h, binary.BigEndian, uint16(len(kv[1])))
		h.WriteString(kv[1])
	}
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(12+h.Len()+len(payload)+4))
	_ = binary.Write(&b, binary.BigEndian, uint32(h.Len()))
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	b.Write(h.Bytes())
	b.Write(payload)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(b.Bytes()))
	return b.Bytes()
}

func bedrockChunk(event string) []byte {
	payload, _ := json.Marshal(map[string]string{"bytes": base64.StdEncoding.EncodeToString([]byte(event))})
	return eventFrame([][2]string{{":event-type", "chunk"}, {":message-type", "event"}, {":content-type", "application/json"}}, payload)
}

// bedrockUpstream answers InvokeModel and InvokeModelWithResponseStream.
func bedrockUpstream(w http.ResponseWriter, r *http.Request, body []byte) {
	switch r.URL.EscapedPath() {
	case "/model/anthropic.claude-x-v1%3A0/invoke":
		writeBody(w, 200, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"hello from bedrock"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":5}}`)
	case "/model/anthropic.claude-x-v1%3A0/invoke-with-response-stream":
		w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
		w.WriteHeader(200)
		for _, ev := range []string{
			`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello bedrock stream"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		} {
			_, _ = w.Write(bedrockChunk(ev))
		}
	default:
		writeBody(w, 404, `{"message":"not found"}`)
	}
}

func TestBedrock(t *testing.T) {
	up := newFake(t, bedrockUpstream)
	p := newProvider("br", "bedrock", map[string]string{"anthropic": up.srv.URL})
	p.Credential = "AKIDEXAMPLE:secret"
	p.Options = map[string]string{"region": "us-west-2"}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("claude", routing.StrategyPriority, target("br", "anthropic.claude-x-v1:0", 0, 0))})

	r := e.do(http.MethodPost, "/v1/messages", fmt.Sprintf(messagesBody, "claude"), map[string]string{"X-Api-Key": e.key})
	if r.status != 200 || dig(r.json, "content", 0, "text") != "hello from bedrock" {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	req, body := up.request()
	auth := req.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261214/us-west-2/bedrock/aws4_request, SignedHeaders=content-length;content-type;host;x-amz-date, Signature=") {
		t.Errorf("Authorization %q", auth)
	}
	if body["model"] != nil || body["stream"] != nil || body["anthropic_version"] != "bedrock-2023-05-31" {
		t.Errorf("body %v", body)
	}
	if rec := e.rec.last(t); rec.InputTokens != 10 || rec.OutputTokens != 5 {
		t.Errorf("record %+v", rec)
	}

	r = e.post("/v1/chat/completions", fmt.Sprintf(chatStream, "claude"))
	if r.status != 200 || !strings.Contains(r.body, "hello bedrock stream") || !strings.Contains(r.body, "[DONE]") {
		t.Fatalf("stream %d: %s", r.status, r.body)
	}
	if req, body := up.request(); req.Header.Get("Accept") != "application/vnd.amazon.eventstream" || body["stream"] != nil {
		t.Errorf("stream request %v %v", req.Header, body)
	}
	if rec := e.rec.last(t); !rec.Stream || rec.OutputTokens != 5 {
		t.Errorf("stream record %+v", rec)
	}
	// Bedrock cannot count; weir estimates.
	r = e.do(http.MethodPost, "/v1/messages/count_tokens", fmt.Sprintf(messagesBody, "claude"), map[string]string{"X-Api-Key": e.key})
	if r.status != 200 || r.header.Get(CountHeader) != "estimate" {
		t.Errorf("count %d %v", r.status, r.header)
	}
}

func TestBedrockAPIKey(t *testing.T) {
	up := newFake(t, bedrockUpstream)
	p := newProvider("br", "bedrock", map[string]string{"anthropic": up.srv.URL})
	p.Credential = "ABSKexample"
	p.Options = map[string]string{"region": "eu-central-1"}
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{newRoute("claude", routing.StrategyPriority, target("br", "anthropic.claude-x-v1:0", 0, 0))})
	if r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, "claude")); r.status != 200 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if req, _ := up.request(); req.Header.Get("Authorization") != "Bearer ABSKexample" || req.Header.Get("X-Amz-Date") != "" {
		t.Errorf("headers %v", req.Header)
	}
}

func TestAzureOpenAI(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.Header.Get("Api-Key") != "sk-az" || r.Header.Get("Authorization") != "" {
			writeBody(w, 401, `{"error":{"code":"401","message":"Access denied due to invalid subscription key."}}`)
			return
		}
		switch r.URL.Path + "?" + r.URL.RawQuery {
		case "/openai/v1/chat/completions?", "/openai/deployments/dep-1/chat/completions?api-version=2024-10-21":
			r.URL.Path = "/v1/chat/completions"
			openAIUpstream(w, r, body)
		default:
			writeBody(w, 404, `{"error":{"code":"404","message":"Resource not found"}}`)
		}
	})
	eps := map[string]string{"openai": up.srv.URL + "/openai", "responses": up.srv.URL + "/openai"}
	v1, dated := newProvider("az", "azure-openai", eps), newProvider("azd", "azure-openai", eps)
	dated.Options = map[string]string{"api_version": "2024-10-21"}
	v1.Credential, dated.Credential = "sk-az", "sk-az"
	e := newEnv(t, []upstream.Provider{v1, dated}, []routing.Route{
		newRoute("a", routing.StrategyPriority, target("az", "dep-1", 0, 0)),
		newRoute("b", routing.StrategyPriority, target("azd", "dep-1", 0, 0)),
	})
	for _, route := range []string{"a", "b"} {
		r := e.post("/v1/chat/completions", fmt.Sprintf(chatBody, route))
		if r.status != 200 || dig(r.json, "choices", 0, "message", "content") != "hello from openai" {
			t.Errorf("%s: %d %s", route, r.status, r.body)
		}
	}
	if _, body := up.request(); body["model"] != "dep-1" {
		t.Errorf("body %v", body)
	}
}
