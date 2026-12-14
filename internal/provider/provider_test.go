package provider

import (
	"errors"
	"net/http"
	"testing"

	"github.com/luminyra/weir/internal/core"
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
			if _, ok := map[string]bool{"openai": true, "responses": true, "anthropic": true, "gemini": true}[d]; !ok {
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
	eps, err := Endpoints(&core.Provider{Name: "a", Preset: "anthropic"})
	if err != nil {
		t.Fatal(err)
	}
	a := eps["anthropic"]
	if a.Base != "https://api.anthropic.com" || a.Auth != AuthXAPIKey || a.Compat {
		t.Errorf("anthropic %+v", a)
	}
	eps, _ = Endpoints(&core.Provider{Name: "o", Preset: "openai"})
	if eps["openai"].Compat || eps["responses"].Base == "" {
		t.Errorf("openai %+v", eps)
	}
	eps, _ = Endpoints(&core.Provider{Name: "d", Preset: "deepseek", Endpoints: map[string]string{"openai": "https://proxy.example.com/v1/"}})
	if e := eps["openai"]; !e.Compat || e.Base != "https://proxy.example.com/v1" {
		t.Errorf("override %+v", e)
	}
	if eps["anthropic"].Auth != AuthBoth {
		t.Errorf("deepseek anthropic auth %q", eps["anthropic"].Auth)
	}
	eps, _ = Endpoints(&core.Provider{Name: "c", Endpoints: map[string]string{"anthropic": "http://x"}})
	if eps["anthropic"].Auth != AuthBoth {
		t.Errorf("custom anthropic auth %q", eps["anthropic"].Auth)
	}
	if _, err := Endpoints(&core.Provider{Name: "x", Preset: "nope"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("unknown preset: %v", err)
	}
	if _, err := Endpoints(&core.Provider{Name: "x", Preset: "openai-compatible"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no endpoint: %v", err)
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
	} {
		if got := tc.e.URL(tc.op, "m/1", tc.stream); got != tc.want {
			t.Errorf("%s %d: %s, want %s", tc.e.Dialect, tc.op, got, tc.want)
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
		tc.e.Authorize(h, "k")
		if h.Get(tc.key) != tc.value || (h.Get("Authorization") != "") != tc.bearer {
			t.Errorf("%+v: %v", tc.e, h)
		}
	}
	h := http.Header{}
	(Endpoint{Dialect: "openai"}).Authorize(h, "")
	if len(h) != 0 {
		t.Errorf("empty credential set %v", h)
	}
}

func TestChoose(t *testing.T) {
	eps := map[string]Endpoint{"openai": {Dialect: "openai"}, "anthropic": {Dialect: "anthropic"}}
	for client, want := range map[string]string{"openai": "openai", "anthropic": "anthropic", "responses": "openai", "gemini": "openai"} {
		if e, ok := Choose(eps, client, false); !ok || e.Dialect != want {
			t.Errorf("%s: %s %v", client, e.Dialect, ok)
		}
	}
	if _, ok := Choose(eps, "responses", true); ok {
		t.Error("stateful request sent to another dialect")
	}
	if e, ok := Choose(map[string]Endpoint{"responses": {Dialect: "responses"}}, "responses", true); !ok || e.Dialect != "responses" {
		t.Error("stateful request not sent to its dialect")
	}
	if _, ok := Choose(nil, "openai", false); ok {
		t.Error("chose from nothing")
	}
}
