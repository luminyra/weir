package inference

import (
	"testing"

	"github.com/luminyra/weir/internal/domain/routing"
)

// The limits set for "<preset>/<model>" hold at that preset's providers, each
// over the one of the model.
func TestLimitsOfAPreset(t *testing.T) {
	r := &Router{}
	st := &State{models: map[string]routing.Model{
		"gpt-x":        {Name: "gpt-x", ContextWindow: 1000, MaxOutputTokens: 100},
		"openai/gpt-x": {Name: "openai/gpt-x", ContextWindow: 2000},
	}}
	at := func(preset string) Candidate {
		return Candidate{Target: routing.Target{Model: "GPT-x"}, Up: &Upstream{Preset: preset}}
	}
	cands := []Candidate{at("openai"), at("azure-openai"), at("")}
	r.Limits(st, cands)
	for i, want := range [][2]int{{2000, 100}, {1000, 100}, {1000, 100}} {
		if got := [2]int{cands[i].Window, cands[i].Output}; got != want {
			t.Errorf("%q: %v, want %v", cands[i].Up.Preset, got, want)
		}
	}
}
