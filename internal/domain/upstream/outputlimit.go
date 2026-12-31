package upstream

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// answerLimits are the vendors whose max_tokens limits the answer of a model
// but not its reasoning, by preset and dialect, each with its models that limit
// both, as the vendor documents them. A name that ends in * is a prefix.
var answerLimits = map[string]map[string][]string{
	PresetVolcengine: {
		DialectOpenAI: {"doubao-seed-2-2-turbo-261215", "coze-2-2-turbo-261215", "deepseek-v4-1-flash-*", "kimi-k3-2-flash-261221"},
	},
	PresetBailian: {
		DialectOpenAI: {"qwen4-max", "deepseek-v4.1-flash*", "deepseek-v4-pro", "deepseek-v4-pro-0813", "deepseek-v4-flash-0731", "glm-5.3"},
		DialectAnthropic: {"qwen4-max", "qwen3.8-max", "qwen3.8-flash", "deepseek-v4.1-flash*", "deepseek-v4-pro", "deepseek-v4-pro-0813",
			"deepseek-v4-flash-0731", "glm-5.3"},
	},
	PresetSiliconFlow: {DialectOpenAI: nil},
}

// LimitsAnswer reports whether max_tokens limits only the answer of a model at
// an endpoint of a preset, so that the model may reason, at a price, beyond it.
func LimitsAnswer(preset, dialect, model string) bool {
	both, ok := answerLimits[preset][dialect]
	model = strings.ToLower(model)
	return ok && !slices.ContainsFunc(both, func(name string) bool {
		prefix, cut := strings.CutSuffix(name, "*")
		return model == name || cut && strings.HasPrefix(model, prefix)
	})
}

var (
	// arkDate is the version that ends the names of Ark's models.
	arkDate = regexp.MustCompile(`-(\d{6})$`)
	// bailianModel is a family of Bailian's models and a version of it.
	bailianModel = regexp.MustCompile(`^(qwen|kimi-k|minimax-m|deepseek-v)(\d+)(?:\.(\d+))?(-max|-plus|-flash)?(?:-|$)`)
	// bailianSince is the first version of each family that takes
	// max_completion_tokens.
	bailianSince = map[string]float64{"qwen-max": 3.7, "qwen-plus": 3.5, "qwen-flash": 3.5, "kimi-k": 2.5, "minimax-m": 2.5, "deepseek-v": 4}
	bailianGLM   = []string{"glm-5.3", "glm-5.2", "glm-5.2-fast-preview", "glm-5.1", "glm-5", "zhipu/glm-5.3", "zhipu/glm-5.3-flash",
		"zhipu/glm-5.3-flashx", "zhipu/glm-5.2", "zhipu/glm-5.1", "zhipu/glm-5"}
)

// TotalLimit reports whether a model of a preset for which [LimitsAnswer] holds
// takes max_completion_tokens in Chat Completions, which limits its reasoning
// and its answer together, and the most it may be, zero for the model's own
// limit. It is false for a model whose support is not documented, which may
// ignore the member.
func TotalLimit(preset, model string) (most int, ok bool) {
	model = strings.ToLower(model)
	switch preset {
	case PresetVolcengine:
		m := arkDate.FindStringSubmatch(model)
		return 65536, m != nil && m[1] >= "250528" && !strings.Contains(model, "-translation-")
	case PresetBailian:
		if slices.Contains(bailianGLM, model) {
			return 0, true
		}
		m := bailianModel.FindStringSubmatch(model)
		if m == nil || model == "deepseek-v4-flash" {
			return 0, false
		}
		family := m[1]
		if family == "qwen" {
			family += m[4]
		}
		version, _ := strconv.ParseFloat(m[2]+"."+m[3]+"0", 64)
		since, known := bailianSince[family]
		return 0, known && version >= since
	}
	return 0, false
}
