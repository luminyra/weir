// The brand whose mark the console shows beside a provider or a model: the
// name of a file in src/assets/brands, without its extension.

const presets: Record<string, string> = {
  anthropic: "anthropic",
  "claude-oauth": "claude",
  openai: "openai",
  codex: "codex",
  "chatgpt-plan": "openai",
  "grok-oauth": "xai",
  gemini: "gemini",
  deepseek: "deepseek",
  moonshot: "moonshot",
  zhipu: "zhipu",
  bailian: "bailian",
  volcengine: "volcengine",
  minimax: "minimax",
  tokenhub: "tencentcloud",
  qianfan: "baiducloud",
  spark: "spark",
  siliconflow: "siliconcloud",
  openrouter: "openrouter",
  xai: "xai",
  mistral: "mistral",
  groq: "groq",
  ollama: "ollama",
  voyage: "voyage",
  jina: "jina",
  cohere: "cohere",
  vertex: "vertexai",
  bedrock: "bedrock",
  "azure-openai": "azure",
};

// brandOfPreset is the brand of a provider preset, or undefined for a
// custom endpoint or a preset without a mark.
export function brandOfPreset(preset?: string): string | undefined {
  return preset ? presets[preset] : undefined;
}

// A model's vendor, read from its name. Each pattern starts a name or a
// segment of one, so that "anthropic.claude-…" on Bedrock and
// "openai/gpt-…" on OpenRouter are read as well.
const start = String.raw`(?:^|[/.:@\s])`;
const models: [RegExp, string][] = (
  [
    [String.raw`claude`, "claude"],
    [String.raw`(?:gpt|chatgpt|o[134](?:-|$)|codex|text-embedding-(?:3|ada)|whisper|tts-|dall-e|gpt-image|davinci|babbage|omni-moderation)`, "openai"],
    [String.raw`gemini`, "gemini"],
    [String.raw`gemma`, "gemma"],
    [String.raw`deepseek`, "deepseek"],
    [String.raw`(?:kimi|moonshot)`, "kimi"],
    [String.raw`(?:glm|chatglm|cogview|cogvideo|charglm|codegeex)`, "zhipu"],
    [String.raw`(?:qwen|qwq|qvq|tongyi|text-embedding-v|gte-rerank)`, "qwen"],
    [String.raw`(?:doubao|seed-|seedream|seedance)`, "doubao"],
    [String.raw`(?:minimax|abab)`, "minimax"],
    [String.raw`hunyuan`, "hunyuan"],
    [String.raw`ernie`, "wenxin"],
    [String.raw`(?:spark|generalv|4\.0ultra)`, "spark"],
    [String.raw`grok`, "grok"],
    [String.raw`(?:mistral|mixtral|codestral|magistral|devstral|pixtral|ministral|voxtral)`, "mistral"],
    [String.raw`(?:llama|meta-llama)`, "meta"],
    [String.raw`(?:command|c4ai|embed-(?:english|multilingual|v4)|rerank-(?:english|multilingual|v3))`, "cohere"],
    [String.raw`voyage`, "voyage"],
    [String.raw`jina`, "jina"],
    [String.raw`step-`, "stepfun"],
    [String.raw`yi-`, "yi"],
    [String.raw`baichuan`, "baichuan"],
    [String.raw`nemotron`, "nvidia"],
  ] as const
).map(([p, b]) => [new RegExp(start + p, "i"), b]);

// brandOfModel is the vendor of a model by its name, or undefined when
// the name does not say.
export function brandOfModel(model?: string): string | undefined {
  if (!model) return undefined;
  return models.find(([re]) => re.test(model))?.[1];
}

// The marks in one color, drawn in ink, which the dark scheme inverts.
export const monochrome = new Set(["anthropic", "grok", "groq", "jina", "kimi", "moonshot", "ollama", "openai", "xai", "yi"]);

// The colored marks too dark to read on the dark scheme's card: their
// tiles turn light there.
export const dimInDark = new Set(["zhipu", "wenxin", "voyage", "qwen", "doubao"]);
