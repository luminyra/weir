package provider

import (
	"errors"
	"net/http"
	"testing"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestPresets(t *testing.T) {
	list := Presets()
	if len(list) < 10 {
		t.Fatalf("%d presets", len(list))
	}
	seen := map[string]bool{}
	for _, p := range list {
		if p.ID == "" || p.Name == "" || seen[p.ID] {
			t.Errorf("bad or duplicate preset %+v", p)
		}
		seen[p.ID] = true
		for d, u := range p.Endpoints {
			if _, ok := map[string]bool{"openai": true, "responses": true, "anthropic": true, "gemini": true, "rerank": true, "decisions": true}[d]; !ok {
				t.Errorf("%s: dialect %q", p.ID, d)
			}
			if u == "" {
				t.Errorf("%s: empty %s endpoint", p.ID, d)
			}
		}
	}
	for _, id := range []string{"anthropic", "openai", "gemini", "openai-compatible", "anthropic-compatible", "deepseek"} {
		if _, ok := LookupPreset(id); !ok {
			t.Errorf("no preset %s", id)
		}
	}
	if _, ok := LookupPreset("nope"); ok {
		t.Error("unknown preset found")
	}
}

func TestEndpoints(t *testing.T) {
	eps, err := Endpoints(&upstream.Provider{Name: "a", Preset: "anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	a := eps["anthropic"]
	if a.Base != "https://api.anthropic.com" || a.Auth != AuthXAPIKey || a.Compat {
		t.Errorf("anthropic %+v", a)
	}
	eps, _ = Endpoints(&upstream.Provider{Name: "o", Preset: "openai"})
	if eps["openai"].Compat || eps["responses"].Base == "" {
		t.Errorf("openai %+v", eps)
	}
	eps, _ = Endpoints(&upstream.Provider{Name: "d", Preset: "deepseek", Endpoints: map[string]string{"openai": "https://proxy.example.com/v1/"}})
	if e := eps["openai"]; !e.Compat || e.Base != "https://proxy.example.com/v1" {
		t.Errorf("override %+v", e)
	}
	if eps["anthropic"].Auth != AuthBoth {
		t.Errorf("deepseek anthropic auth %q", eps["anthropic"].Auth)
	}
	eps, _ = Endpoints(&upstream.Provider{Name: "c", Endpoints: map[string]string{"anthropic": "http://x"}})
	if eps["anthropic"].Auth != AuthBoth {
		t.Errorf("custom anthropic auth %q", eps["anthropic"].Auth)
	}
	if _, err := Endpoints(&upstream.Provider{Name: "x", Preset: "nope"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unknown preset: %v", err)
	}
	if _, err := Endpoints(&upstream.Provider{Name: "x", Preset: "openai-compatible"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("no endpoint: %v", err)
	}
}

// Presets offer the image APIs their vendors document, and a server of
// the admin's own all of them.
func TestImageURL(t *testing.T) {
	const gen, edit = "/images/generations", "/images/edits"
	for preset, want := range map[string][3]string{
		"openai": {gen, edit, edit}, "xai": {gen, "", edit}, "zhipu": {gen}, "bailian": {gen}, "volcengine": {gen}, "siliconflow": {gen},
		"deepseek": {}, "openrouter": {}, "groq": {}, "openai-compatible": {gen, edit, edit}, "": {gen, edit, edit},
	} {
		eps, err := Endpoints(&upstream.Provider{Name: "p", Preset: preset, Endpoints: map[string]string{"openai": "https://x/v1", "responses": "https://x/v1"}})
		if err != nil {
			t.Fatal(err)
		}
		for i, op := range []Op{upstream.OpImage, upstream.OpImageEdit, upstream.OpImageEditJSON} {
			if want[i] != "" {
				want[i] = "https://x/v1" + want[i]
			}
			if got := URL(eps["openai"], op, "m", false); got != want[i] {
				t.Errorf("%s %d: %q, want %q", preset, op, got, want[i])
			}
			if got := URL(eps["responses"], op, "m", false); got != "" {
				t.Errorf("%s responses %d: %q", preset, op, got)
			}
		}
	}
	for version, want := range map[string][2]string{
		"":        {"https://r.openai.azure.com/openai/v1/images/generations", "https://r.openai.azure.com/openai/v1/images/edits"},
		"preview": {"https://r.openai.azure.com/openai/deployments/d/images/generations?api-version=preview", "https://r.openai.azure.com/openai/deployments/d/images/edits?api-version=preview"},
	} {
		eps, err := Endpoints(&upstream.Provider{Name: "p", Preset: "azure-openai", Options: map[string]string{"resource": "r", "api_version": version}})
		if err != nil {
			t.Fatal(err)
		}
		if a, b := URL(eps["openai"], upstream.OpImage, "d", false), URL(eps["openai"], upstream.OpImageEdit, "d", false); a != want[0] || b != want[1] {
			t.Errorf("azure %q: %s %s", version, a, b)
		}
		if got := URL(eps["openai"], upstream.OpImageEditJSON, "d", false); got != "" {
			t.Errorf("azure takes no JSON edits: %s", got)
		}
	}
	if got := URL(Endpoint{Dialect: "gemini", Base: "https://v", Platform: upstream.PlatformVertex, Images: []string{"generations"}}, upstream.OpImage, "m", false); got != "" {
		t.Errorf("vertex: %s", got)
	}
}

func TestURL(t *testing.T) {
	for _, tc := range []struct {
		e      Endpoint
		op     Op
		stream bool
		want   string
	}{
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpGenerate, true, "https://x/v1/chat/completions"},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpModels, false, "https://x/v1/models"},
		{Endpoint{Dialect: "responses", Base: "https://x/v1"}, OpGenerate, false, "https://x/v1/responses"},
		{Endpoint{Dialect: "responses", Base: "https://x/v1"}, OpModels, false, "https://x/v1/models"},
		{Endpoint{Dialect: "anthropic", Base: "https://x"}, OpGenerate, false, "https://x/v1/messages"},
		{Endpoint{Dialect: "anthropic", Base: "https://x"}, OpCountTokens, false, "https://x/v1/messages/count_tokens"},
		{Endpoint{Dialect: "anthropic", Base: "https://x"}, OpModels, false, "https://x/v1/models"},
		{Endpoint{Dialect: "gemini", Base: "https://g/v1beta"}, OpGenerate, false, "https://g/v1beta/models/m%2F1:generateContent"},
		{Endpoint{Dialect: "gemini", Base: "https://g/v1beta"}, OpGenerate, true, "https://g/v1beta/models/m%2F1:streamGenerateContent?alt=sse"},
		{Endpoint{Dialect: "gemini", Base: "https://g/v1beta"}, OpCountTokens, false, "https://g/v1beta/models/m%2F1:countTokens"},
		{Endpoint{Dialect: "gemini", Base: "https://g/v1beta"}, OpModels, false, "https://g/v1beta/models"},
		{Endpoint{Dialect: "other", Base: "https://o"}, OpGenerate, false, "https://o"},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpEmbed, false, "https://x/v1/embeddings"},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpRerank, false, ""},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpTranscribe, false, "https://x/v1/audio/transcriptions"},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpTranslate, true, "https://x/v1/audio/translations"},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpSpeech, false, "https://x/v1/audio/speech"},
		{Endpoint{Dialect: "responses", Base: "https://x/v1"}, OpSpeech, false, ""},
		{Endpoint{Dialect: "rerank", Base: "https://r/v1"}, OpTranscribe, false, ""},
		{Endpoint{Dialect: "anthropic", Base: "https://x"}, OpEmbed, false, ""},
		{Endpoint{Dialect: "rerank", Base: "https://r/v1"}, OpRerank, false, "https://r/v1/rerank"},
		{Endpoint{Dialect: "rerank", Base: "https://r/v1"}, OpGenerate, false, ""},
		{Endpoint{Dialect: "rerank", Base: "https://r/v1"}, OpModels, false, ""},
		{Endpoint{Dialect: "decisions", Base: "https://d/v1"}, OpDecide, false, "https://d/v1/decisions"},
		{Endpoint{Dialect: "decisions", Base: "https://d/v1"}, OpGenerate, false, ""},
		{Endpoint{Dialect: "decisions", Base: "https://d/v1"}, OpModels, false, ""},
		{Endpoint{Dialect: "decisions", Base: "https://d/v1"}, OpRerank, false, ""},
		{Endpoint{Dialect: "openai", Base: "https://x/v1"}, OpDecide, false, ""},
		{Endpoint{Dialect: "rerank", Base: "https://r/v1"}, OpDecide, false, ""},
		{Endpoint{Dialect: "decisions", Base: "https://d/v1", Platform: "azure"}, OpDecide, false, ""},
	} {
		if got := URL(tc.e, tc.op, "m/1", tc.stream); got != tc.want {
			t.Errorf("%s %d: %s, want %s", tc.e.Dialect, tc.op, got, tc.want)
		}
	}
}

// Bailian transcribes with DashScope's own API, on the host of whichever
// endpoint the provider has, and does not translate audio.
func TestDashScopeTranscription(t *testing.T) {
	const path = "/api/v1/services/aigc/multimodal-generation/generation"
	for _, tc := range []struct{ preset, base, transcribe, translate string }{
		{"bailian", "", "https://dashscope.aliyuncs.com" + path, ""},
		{"bailian", "https://ws.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/", "https://ws.cn-beijing.maas.aliyuncs.com" + path, ""},
		{"bailian", "https://ws.cn-beijing.maas.aliyuncs.com/api/v1", "https://ws.cn-beijing.maas.aliyuncs.com" + path, ""},
		// An OpenAI-compatible relay in Bailian's place serves OpenAI's paths.
		{"bailian", "https://relay/v1", "https://relay/v1/audio/transcriptions", "https://relay/v1/audio/translations"},
		{"openai", "", "https://api.openai.com/v1/audio/transcriptions", "https://api.openai.com/v1/audio/translations"},
	} {
		p := &upstream.Provider{Name: "p", Preset: tc.preset}
		if tc.base != "" {
			p.Endpoints = map[string]string{"openai": tc.base}
		}
		eps, err := Endpoints(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := URL(eps["openai"], OpTranscribe, "m", false); got != tc.transcribe {
			t.Errorf("%s %s transcribes at %s", tc.preset, tc.base, got)
		}
		if got := URL(eps["openai"], OpTranslate, "m", false); got != tc.translate {
			t.Errorf("%s %s translates at %s", tc.preset, tc.base, got)
		}
	}
}

func TestAuthorize(t *testing.T) {
	for _, tc := range []struct {
		e          Endpoint
		key, value string
		bearer     bool
	}{
		{Endpoint{Dialect: "anthropic", Auth: AuthXAPIKey}, "X-Api-Key", "k", false},
		{Endpoint{Dialect: "anthropic", Auth: AuthBoth}, "X-Api-Key", "k", true},
		{Endpoint{Dialect: "gemini"}, "X-Goog-Api-Key", "k", false},
		{Endpoint{Dialect: "openai"}, "Authorization", "Bearer k", true},
	} {
		h := http.Header{}
		Authorize(tc.e, h, "k")
		if h.Get(tc.key) != tc.value || (h.Get("Authorization") != "") != tc.bearer {
			t.Errorf("%+v: %v", tc.e, h)
		}
	}
	h := http.Header{}
	Authorize(Endpoint{Dialect: "openai"}, h, "")
	if len(h) != 0 {
		t.Errorf("empty credential set %v", h)
	}
}

func TestPlatformEndpoints(t *testing.T) {
	sa := `{"type":"service_account","project_id":"keyproj","client_email":"a@b","private_key":"x"}`
	eps, err := Endpoints(&upstream.Provider{Name: "v", Preset: "vertex", Credential: sa})
	if err != nil {
		t.Fatal(err)
	}
	if e := eps["anthropic"]; e.Platform != "vertex" || e.Base != "https://aiplatform.googleapis.com/v1/projects/keyproj/locations/global/publishers/anthropic" {
		t.Errorf("vertex global %+v", e)
	}
	eps, _ = Endpoints(&upstream.Provider{Name: "v", Preset: "vertex", Options: map[string]string{"region": "europe-west1", "project": "p"}})
	if e := eps["gemini"]; e.Base != "https://europe-west1-aiplatform.googleapis.com/v1/projects/p/locations/europe-west1/publishers/google" {
		t.Errorf("vertex regional %+v", e)
	}
	if _, err := Endpoints(&upstream.Provider{Name: "v", Preset: "vertex", Credential: "token"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("vertex without a project: %v", err)
	}
	eps, _ = Endpoints(&upstream.Provider{Name: "b", Preset: "bedrock", Options: map[string]string{"region": "us-east-1"}})
	if e := eps["anthropic"]; e.Base != "https://bedrock-runtime.us-east-1.amazonaws.com" || e.Region != "us-east-1" {
		t.Errorf("bedrock %+v", e)
	}
	if _, err := Endpoints(&upstream.Provider{Name: "b", Preset: "bedrock", Endpoints: map[string]string{"anthropic": "http://x"}}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bedrock without a region: %v", err)
	}
	eps, _ = Endpoints(&upstream.Provider{Name: "a", Preset: "azure-openai", Options: map[string]string{"resource": "res", "api_version": "2024-10-21"}})
	if e := eps["openai"]; e.Base != "https://res.openai.azure.com/openai" || e.APIVersion != "2024-10-21" || e.Compat {
		t.Errorf("azure %+v", e)
	}
	// A custom provider names its platform.
	eps, err = Endpoints(&upstream.Provider{Name: "c", Endpoints: map[string]string{"anthropic": "https://gw.example.com/{region}"},
		Options: map[string]string{"platform": "bedrock", "region": "us-east-2"}})
	if err != nil || eps["anthropic"].Platform != "bedrock" || eps["anthropic"].Base != "https://gw.example.com/us-east-2" {
		t.Errorf("custom bedrock %+v %v", eps, err)
	}
	if _, err := Endpoints(&upstream.Provider{Name: "c", Endpoints: map[string]string{"openai": "https://x"}, Options: map[string]string{"platform": "bedrock", "region": "r"}}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bedrock openai: %v", err)
	}
	if _, err := Endpoints(&upstream.Provider{Name: "c", Endpoints: map[string]string{"openai": "https://x/{oops"}}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("unclosed placeholder: %v", err)
	}
}

func TestPlatformURL(t *testing.T) {
	vx := Endpoint{Dialect: "anthropic", Platform: "vertex", Base: "https://v/publishers/anthropic"}
	vg := Endpoint{Dialect: "gemini", Platform: "vertex", Base: "https://v/publishers/google"}
	br := Endpoint{Dialect: "anthropic", Platform: "bedrock", Base: "https://b"}
	az := Endpoint{Dialect: "openai", Platform: "azure", Base: "https://a/openai"}
	azr := Endpoint{Dialect: "responses", Platform: "azure", Base: "https://a/openai"}
	azv := Endpoint{Dialect: "openai", Platform: "azure", Base: "https://a/openai", APIVersion: "2024-10-21"}
	azvr := Endpoint{Dialect: "responses", Platform: "azure", Base: "https://a/openai", APIVersion: "2025-04-01-preview"}
	for _, tc := range []struct {
		e      Endpoint
		op     Op
		stream bool
		want   string
	}{
		{vx, OpGenerate, false, "https://v/publishers/anthropic/models/claude-x@1:rawPredict"},
		{vx, OpGenerate, true, "https://v/publishers/anthropic/models/claude-x@1:streamRawPredict"},
		{vx, OpCountTokens, false, "https://v/publishers/anthropic/models/count-tokens:rawPredict"},
		{vx, OpModels, false, ""},
		{vg, OpGenerate, false, "https://v/publishers/google/models/claude-x@1:generateContent"},
		{vg, OpGenerate, true, "https://v/publishers/google/models/claude-x@1:streamGenerateContent?alt=sse"},
		{vg, OpCountTokens, false, "https://v/publishers/google/models/claude-x@1:countTokens"},
		{vg, OpModels, false, ""},
		{Endpoint{Dialect: "openai", Platform: "vertex"}, OpGenerate, false, ""},
		{br, OpGenerate, false, "https://b/model/claude-x@1/invoke"},
		{br, OpGenerate, true, "https://b/model/claude-x@1/invoke-with-response-stream"},
		{br, OpCountTokens, false, ""},
		{az, OpGenerate, false, "https://a/openai/v1/chat/completions"},
		{az, OpModels, false, "https://a/openai/v1/models"},
		{az, OpCountTokens, false, ""},
		{azr, OpGenerate, false, "https://a/openai/v1/responses"},
		{azr, OpCountTokens, false, ""},
		{azv, OpGenerate, true, "https://a/openai/deployments/claude-x@1/chat/completions?api-version=2024-10-21"},
		{azv, OpModels, false, "https://a/openai/models?api-version=2024-10-21"},
		{azv, OpCountTokens, false, ""},
		{azvr, OpGenerate, false, "https://a/openai/responses?api-version=2025-04-01-preview"},
		{az, OpEmbed, false, "https://a/openai/v1/embeddings"},
		{azv, OpEmbed, false, "https://a/openai/deployments/claude-x@1/embeddings?api-version=2024-10-21"},
		{vg, OpEmbed, false, ""},
		{br, OpEmbed, false, ""},
		{az, OpTranscribe, false, "https://a/openai/v1/audio/transcriptions"},
		{azv, OpSpeech, false, "https://a/openai/deployments/claude-x@1/audio/speech?api-version=2024-10-21"},
		{vg, OpTranscribe, false, ""},
		{br, OpSpeech, false, ""},
	} {
		if got := URL(tc.e, tc.op, "claude-x@1", tc.stream); got != tc.want {
			t.Errorf("%s/%s op %d: %q, want %q", tc.e.Platform, tc.e.Dialect, tc.op, got, tc.want)
		}
	}
	if got := URL(br, OpGenerate, "us.anthropic.claude-v1:0", false); got != "https://b/model/us.anthropic.claude-v1%3A0/invoke" {
		t.Errorf("bedrock colon %q", got)
	}
	if !vx.Serves("Claude-x") || vx.Serves("gemini-2") || !vg.Serves("gemini-2") || vg.Serves("claude-x") || !br.Serves("gemini") {
		t.Error("Serves")
	}
	h := http.Header{}
	Authorize(az, h, "k")
	if h.Get("Api-Key") != "k" || h.Get("Authorization") != "" {
		t.Errorf("azure auth %v", h)
	}
}

func TestShape(t *testing.T) {
	body := []byte(`{"model":"m","stream":true,"max_tokens":5}`)
	vx := Endpoint{Dialect: "anthropic", Platform: "vertex"}
	got, err := Shape(vx, OpGenerate, body, []string{"a-1,b-2", " a-1"})
	if err != nil || string(got) != `{"anthropic_beta":["a-1","b-2"],"anthropic_version":"vertex-2023-10-16","max_tokens":5,"stream":true}` {
		t.Errorf("vertex %s %v", got, err)
	}
	got, _ = Shape(Endpoint{Dialect: "anthropic", Platform: "bedrock"}, OpGenerate, body, nil)
	if string(got) != `{"anthropic_version":"bedrock-2023-05-31","max_tokens":5}` {
		t.Errorf("bedrock %s", got)
	}
	got, _ = Shape(vx, OpCountTokens, body, nil)
	if string(got) != `{"max_tokens":5,"model":"m","stream":true}` {
		t.Errorf("vertex count %s", got)
	}
	for _, e := range []Endpoint{{Dialect: "anthropic"}, {Dialect: "gemini", Platform: "vertex"}, {Dialect: "openai", Platform: "azure"}} {
		if got, _ := Shape(e, OpGenerate, body, nil); string(got) != string(body) {
			t.Errorf("%+v changed the body: %s", e, got)
		}
	}
	if _, err := Shape(vx, OpGenerate, []byte("nope"), nil); err == nil {
		t.Error("bad JSON shaped")
	}
}
