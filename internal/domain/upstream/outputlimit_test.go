package upstream

import "testing"

func TestLimitsAnswer(t *testing.T) {
	for _, tc := range []struct {
		preset, dialect, model string
		want                   bool
	}{
		{PresetVolcengine, DialectOpenAI, "doubao-seed-2-1-pro-260915", true},
		{PresetVolcengine, DialectOpenAI, "ep-20260101-abcde", true},
		{PresetVolcengine, DialectOpenAI, "Doubao-Seed-2-2-Turbo-261215", false},
		{PresetVolcengine, DialectOpenAI, "deepseek-v4-1-flash-economy-261214", false},
		{PresetVolcengine, DialectResponses, "doubao-seed-2-1-pro-260915", false},
		{PresetBailian, DialectOpenAI, "qwen3.7-plus", true},
		{PresetBailian, DialectOpenAI, "qwen3.8-flash", true},
		{PresetBailian, DialectAnthropic, "qwen3.8-flash", false},
		{PresetBailian, DialectAnthropic, "qwen3.7-plus", true},
		{PresetBailian, DialectOpenAI, "qwen4-max", false},
		{PresetSiliconFlow, DialectOpenAI, "deepseek-ai/DeepSeek-R1", true},
		{"deepseek", DialectOpenAI, "deepseek-v4-pro", false},
		{PresetCompatible, DialectOpenAI, "qwen3.7-plus", false},
	} {
		if got := LimitsAnswer(tc.preset, tc.dialect, tc.model); got != tc.want {
			t.Errorf("%s %s %s: %t", tc.preset, tc.dialect, tc.model, got)
		}
	}
}

func TestTotalLimit(t *testing.T) {
	for preset, models := range map[string]map[string]bool{
		PresetVolcengine: {
			"doubao-seed-2-1-pro-260915": true, "deepseek-r1-250528": true, "deepseek-r1-250120": false, "doubao-seed-translation-250915": false,
			"doubao-seed-evolving": false, "ep-20260101-abcde": false,
		},
		PresetBailian: {
			"qwen3.7-max": true, "qwen3.6-max": false, "qwen4-max": true, "qwen3.5-plus-2026-04-20": true, "qwen3.8-flash": true, "qwen-plus": false,
			"qwen3-max": false, "qwen3-vl-plus": false, "qwen3.8-omni-flash": false, "qwen3.5-397b-a17b": false, "kimi-k2.5": true, "kimi-k2-thinking": false,
			"kimi-k3.1-pro": true, "kimi/kimi-k3": false, "MiniMax-M2.5": true, "MiniMax-M2.1": false, "glm-5.1": true, "ZHIPU/GLM-5.3": true,
			"glm-4.7": false, "deepseek-v4-pro": true, "deepseek-v4-flash": false, "deepseek-v4.1-flash": true, "deepseek-v3.2": false,
		},
		PresetSiliconFlow: {"deepseek-ai/DeepSeek-V4": false},
	} {
		for model, want := range models {
			if _, got := TotalLimit(preset, model); got != want {
				t.Errorf("%s %s: %t", preset, model, got)
			}
		}
	}
}
