package upstream

import "testing"

func TestChoose(t *testing.T) {
	eps := map[string]Endpoint{"openai": {Dialect: "openai"}, "anthropic": {Dialect: "anthropic"}}
	for client, want := range map[string]string{"openai": "openai", "anthropic": "anthropic", "responses": "openai", "gemini": "openai"} {
		if e, ok := Choose(eps, client, "m", false); !ok || e.Dialect != want {
			t.Errorf("%s: %s %v", client, e.Dialect, ok)
		}
	}
	if _, ok := Choose(eps, "responses", "m", true); ok {
		t.Error("stateful request sent to another dialect")
	}
	if e, ok := Choose(map[string]Endpoint{"responses": {Dialect: "responses"}}, "responses", "m", true); !ok || e.Dialect != "responses" {
		t.Error("stateful request not sent to its dialect")
	}
	if _, ok := Choose(nil, "openai", "m", false); ok {
		t.Error("chose from nothing")
	}
}
