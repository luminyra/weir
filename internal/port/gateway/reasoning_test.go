package gateway

import "testing"

func TestAsksToReason(t *testing.T) {
	for body, want := range map[string]reasoning{
		`{}`: reasoningUnsaid,
		`{"reasoning_effort":null,"reasoning":null,"thinking":null}`: reasoningUnsaid,
		`{"reasoning":{"summary":"auto"}}`:                           reasoningUnsaid,
		`{"generationConfig":{"temperature":1}}`:                     reasoningUnsaid,
		`not JSON`:                                                   reasoningUnsaid,

		`{"reasoning_effort":"low"}`:                                        reasoningOn,
		`{"reasoning":{"effort":"high"}}`:                                   reasoningOn,
		`{"reasoning":{"enabled":true}}`:                                    reasoningOn,
		`{"thinking":{"type":"adaptive"}}`:                                  reasoningOn,
		`{"thinking":{"type":"enabled","budget_tokens":1024}}`:              reasoningOn,
		`{"enable_thinking":true}`:                                          reasoningOn,
		`{"generationConfig":{"thinkingConfig":{"thinkingBudget":-1}}}`:     reasoningOn,
		`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`:  reasoningOn,
		`{"reasoning_effort":"high","enable_thinking":false}`:               reasoningOn,
		`{"thinking":{"type":"disabled"},"reasoning":{"effort":"minimal"}}`: reasoningOn,

		`{"reasoning_effort":"none"}`:                                                          reasoningOff,
		`{"reasoning":{"effort":"none"}}`:                                                      reasoningOff,
		`{"reasoning":{"enabled":false}}`:                                                      reasoningOff,
		`{"thinking":{"type":"disabled"}}`:                                                     reasoningOff,
		`{"thinking":true,"enable_thinking":false}`:                                            reasoningOff,
		`{"chat_template_kwargs":{"thinking":false}}`:                                          reasoningOff,
		`{"chat_template_kwargs":{"enable_thinking":false}}`:                                   reasoningOff,
		`{"generationConfig":{"thinkingConfig":{"thinkingBudget":0,"includeThoughts":false}}}`: reasoningOff,
		`{"generation_config":{"thinking_config":{"thinking_budget":0}}}`:                      reasoningOff,
		`{"extra_body":{"google":{"thinking_config":{"thinking_budget":0}}}}`:                  reasoningOff,
	} {
		if got := asksToReason([]byte(body)); got != want {
			t.Errorf("%s: %d, want %d", body, got, want)
		}
	}
}
