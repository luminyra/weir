import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { test } from "node:test";

import { brandOfModel, brandOfPreset, monochrome } from "./brands.ts";

test("brandOfModel", () => {
  const cases: [string, string | undefined][] = [
    ["claude-sonnet-4-5", "claude"],
    ["anthropic.claude-3-5-haiku-20241022-v1:0", "claude"],
    ["us.anthropic.claude-opus-4-1", "claude"],
    ["openai/gpt-5", "openai"],
    ["gpt-4o-mini", "openai"],
    ["o3-mini", "openai"],
    ["o1", "openai"],
    ["text-embedding-3-small", "openai"],
    ["gemini-2.5-pro", "gemini"],
    ["deepseek-chat", "deepseek"],
    ["kimi-k2-0905-preview", "kimi"],
    ["moonshot-v1-8k", "kimi"],
    ["glm-4.6", "zhipu"],
    ["qwen3-max", "qwen"],
    ["text-embedding-v4", "qwen"],
    ["doubao-seed-1-6", "doubao"],
    ["MiniMax-M2", "minimax"],
    ["grok-4", "grok"],
    ["mistral-large-latest", "mistral"],
    ["meta-llama/llama-3.3-70b-instruct", "meta"],
    ["command-a-03-2025", "cohere"],
    ["voyage-3.5", "voyage"],
    ["jina-embeddings-v3", "jina"],
    ["my-model", undefined],
    ["proto", undefined],
    ["", undefined],
  ];
  for (const [model, brand] of cases) assert.equal(brandOfModel(model), brand, model);
});

test("brandOfPreset", () => {
  assert.equal(brandOfPreset("anthropic"), "anthropic");
  assert.equal(brandOfPreset("siliconflow"), "siliconcloud");
  assert.equal(brandOfPreset("openai-compatible"), undefined);
  assert.equal(brandOfPreset(undefined), undefined);
});

test("every brand has a mark", () => {
  const files = new Set(readdirSync(new URL("../assets/brands", import.meta.url)).map((f) => f.replace(/\.svg$/, "")));
  const presets = ["anthropic", "claude-oauth", "openai", "codex", "chatgpt-plan", "gemini", "deepseek", "moonshot", "zhipu", "bailian", "volcengine", "minimax", "tokenhub", "qianfan", "spark", "siliconflow", "openrouter", "xai", "mistral", "groq", "ollama", "voyage", "jina", "cohere", "vertex", "bedrock", "azure-openai"];
  for (const p of presets) assert.ok(files.has(brandOfPreset(p)!), p);
  for (const b of monochrome) assert.ok(files.has(b), b);
});
