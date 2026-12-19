package translate

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestFor(t *testing.T) {
	for _, name := range []string{"openai", "responses", "anthropic", "gemini"} {
		if For(name, false) == nil {
			t.Errorf("no dialect %s", name)
		}
	}
	if For("openai", true) == For("openai", false) {
		t.Error("compat is the same dialect")
	}
	if For("cobol", false) != nil {
		t.Error("unknown dialect")
	}
}

func TestRequestAndResponse(t *testing.T) {
	oa, an, gm := For("openai", false), For("anthropic", false), For("gemini", false)
	body := []byte(`{"model":"route","messages":[{"role":"user","content":"hi"}]}`)
	info, err := Peek(body)
	if err != nil || info.Model != "route" {
		t.Fatalf("%+v %v", info, err)
	}
	out, err := Request(body, oa, an, "up", 100, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	if m["model"] != "up" || m["max_tokens"] != float64(100) {
		t.Errorf("anthropic request %s", out)
	}
	// Same dialect: only the model changes.
	out, err = Request(body, oa, oa, "up", 100, false, nil)
	if err != nil || !strings.Contains(string(out), `"up"`) {
		t.Errorf("passthrough %s %v", out, err)
	}
	// A Gemini client's model and stream come from the URL.
	out, err = Request([]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`), gm, an, "up", 50, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(out, &m)
	if m["model"] != "up" || m["stream"] != true {
		t.Errorf("gemini to anthropic %s", out)
	}
	if _, err := Request([]byte(`{"contents":5}`), gm, an, "up", 50, false, nil); err == nil || !IsMalformed(err) {
		t.Errorf("malformed: %v", err)
	}

	resp := []byte(`{"id":"msg","type":"message","role":"assistant","model":"up","content":[{"type":"text","text":"yo"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	out, u, err := Response(resp, an, oa, "route")
	if err != nil || u.Input != 3 || u.Output != 2 || !strings.Contains(string(out), `"route"`) {
		t.Errorf("response %s %+v %v", out, u, err)
	}

	var w bytes.Buffer
	stream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"up\",\"content\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":0}}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	u, err = Stream(context.Background(), strings.NewReader(stream), an, oa, &w, "route", true)
	if err != nil || u.Output != 2 || !strings.Contains(w.String(), "[DONE]") {
		t.Errorf("stream %s %+v %v", w.String(), u, err)
	}
}

func TestErrors(t *testing.T) {
	oa, an := For("openai", false), For("anthropic", false)
	kind, msg := Classify(429, []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"slow"}}`), an)
	if kind != KindRateLimit || msg != "slow" {
		t.Errorf("%v %q", kind, msg)
	}
	status, body := UpstreamError(529, []byte(`{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`), an, oa)
	if status < 500 || !strings.Contains(string(body), "busy") {
		t.Errorf("%d %s", status, body)
	}
	status, body = Error(an, KindAuthentication, 401, "bad key")
	if status != 401 || !strings.Contains(string(body), "authentication_error") {
		t.Errorf("%d %s", status, body)
	}
	if StatusOf(KindNotFound) != 404 {
		t.Error("StatusOf")
	}
	if IsStateful(nil) || IsLossy(nil) || IsMalformed(nil) {
		t.Error("nil classified")
	}
	if out, err := RewriteModel([]byte(`{"model":"a"}`), "b"); err != nil || !strings.Contains(string(out), `"b"`) {
		t.Errorf("%s %v", out, err)
	}
}
