package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
)

// reasoning is what a request says of whether its model should reason.
type reasoning int

// In the order in which one outweighs another.
const (
	reasoningUnsaid reasoning = iota
	reasoningOff
	reasoningOn
)

// thinkingFields are the ways to say it in an object: Claude's, Zhipu's and
// Volcengine's type, Gemini's budget and level, the Responses API's and
// OpenRouter's effort, and the switches of OpenRouter, Qwen and vLLM.
type thinkingFields struct {
	Type     string `json:"type"`
	Effort   string `json:"effort"`
	Level    string `json:"thinkingLevel,case:ignore"`
	Budget   *int   `json:"thinkingBudget,case:ignore"`
	Enabled  *bool  `json:"enabled"`
	Enable   *bool  `json:"enable_thinking"`
	Thinking *bool  `json:"thinking"`
}

func (f thinkingFields) says() reasoning {
	off := false
	for _, word := range []string{f.Type, f.Effort, f.Level} {
		switch strings.ToLower(word) {
		case "":
		case "none", "disabled", "off":
			off = true
		default:
			return reasoningOn
		}
	}
	for _, on := range []*bool{f.Enabled, f.Enable, f.Thinking} {
		if on != nil && *on {
			return reasoningOn
		}
		off = off || on != nil
	}
	if f.Budget != nil && *f.Budget != 0 {
		return reasoningOn
	}
	if off || f.Budget != nil {
		return reasoningOff
	}
	return reasoningUnsaid
}

// asksToReason reads whether a request, of any chat API, asks the model to
// reason or not to. One that says both asks.
func asksToReason(body []byte) reasoning {
	// Members of another type than expected say nothing.
	var r struct {
		Effort     any            `json:"reasoning_effort"`
		Enable     any            `json:"enable_thinking"`
		Reasoning  jsontext.Value `json:"reasoning"`
		Thinking   jsontext.Value `json:"thinking"`
		Template   jsontext.Value `json:"chat_template_kwargs"`
		Generation jsontext.Value `json:"generationConfig,case:ignore"`
		Extra      jsontext.Value `json:"extra_body"` // Gemini's, in Chat Completions
	}
	_ = json.Unmarshal(body, &r)
	var gemini struct {
		Config jsontext.Value `json:"thinkingConfig,case:ignore"`
	}
	var extra struct {
		Google struct {
			Config jsontext.Value `json:"thinkingConfig,case:ignore"`
		} `json:"google"`
	}
	_ = json.Unmarshal(r.Generation, &gemini)
	_ = json.Unmarshal(r.Extra, &extra)

	var top thinkingFields
	top.Effort, _ = r.Effort.(string)
	if on, ok := r.Enable.(bool); ok {
		top.Enable = &on
	}
	out := top.says()
	for _, v := range []jsontext.Value{r.Reasoning, r.Thinking, r.Template, gemini.Config, extra.Google.Config} {
		var f thinkingFields
		if json.Unmarshal(v, &f) != nil {
			continue
		}
		out = max(out, f.says())
	}
	return out
}
