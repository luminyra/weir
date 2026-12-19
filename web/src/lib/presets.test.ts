import assert from "node:assert/strict";
import { test } from "node:test";

import type { PresetModel } from "./api.ts";
import { brief, detailOf, matching, perMillion, picked, providerSuggestions, rate, suggestions, tokens, unlisted } from "./presets.ts";

test("perMillion", () => {
  assert.equal(perMillion(undefined), "—");
  assert.equal(perMillion(0), "$0");
  assert.equal(perMillion(3), "$3");
  assert.equal(perMillion(12.5), "$12.5");
  assert.equal(perMillion(0.15), "$0.15");
  assert.equal(perMillion(0.0028), "$0.0028");
  assert.equal(perMillion(13, "¥"), "¥13");
});

test("rate and brief", () => {
  const m: PresetModel = {
    preset: "anthropic",
    model: "claude-x",
    route: "claude",
    info: { context: 1_000_000 },
    price: { rates: { input_tokens: "3", output_tokens: "15" } },
    currency: "USD",
    source: "https://example.com",
    checked: "2026-12-16",
  };
  assert.equal(rate(m.price, "input_tokens"), 3);
  assert.equal(rate(m.price, "cache_read_tokens"), undefined);
  assert.equal(brief(m), "$3 / $15 · 1M");
  assert.equal(brief({ ...m, charged: { rates: { input_tokens: "0.1", output_tokens: "0" } }, info: {} }), "$0.1");
});

test("tokens", () => {
  assert.equal(tokens(512), "512");
  assert.equal(tokens(131072), "131k");
  assert.equal(tokens(1_048_576), "1.05M");
});

test("suggestions prefer the provider's preset and the route's kind", () => {
  const m = (preset: string, model: string, kind?: string): PresetModel => ({ preset, model, route: model, kind, info: {}, currency: "USD", source: "", checked: "" });
  const known = [m("openai", "gpt-x"), m("openai", "embed-x", "embedding"), m("deepseek", "ds-chat"), m("relay", "gpt-x")];
  assert.deepEqual(
    suggestions(known, "openai", "chat").map((s) => s.value),
    ["gpt-x"],
  );
  assert.deepEqual(
    suggestions(known, undefined, "chat").map((s) => s.value),
    ["gpt-x", "ds-chat"],
  );
  assert.deepEqual(
    suggestions(known, "deepseek", "embedding").map((s) => s.value),
    ["embed-x"],
  );
});

test("a provider's own models come first", () => {
  const m = (preset: string, model: string): PresetModel => ({ preset, model, route: model, info: { context: 128000 }, currency: "USD", source: "", checked: "" });
  const known = [m("deepseek", "ds-chat"), m("deepseek", "ds-reasoner"), m("openai", "gpt-x")];
  assert.equal(detailOf(known, "relay", "gpt-x"), "128k");
  assert.equal(detailOf(known, "relay", "nope"), "");
  assert.deepEqual(
    providerSuggestions(["ds-reasoner", "custom-1"], known, "deepseek", "chat").map((s) => [s.value, s.detail]),
    [
      ["ds-reasoner", "128k"],
      ["custom-1", ""],
      ["ds-chat", "128k"],
    ],
  );
  assert.deepEqual(
    providerSuggestions(undefined, known, "deepseek", "chat").map((s) => s.value),
    ["ds-chat", "ds-reasoner"],
  );
});

test("unlisted models and picking from the upstream", () => {
  assert.equal(unlisted(undefined, "x"), false);
  assert.equal(unlisted([], "x"), false);
  assert.equal(unlisted(["a"], ""), false);
  assert.equal(unlisted(["a"], " a "), false);
  assert.equal(unlisted(["a"], "b"), true);
  assert.deepEqual(picked(["manual", "a", "b"], ["a", "b", "c"], new Set(["c", "a"])), ["manual", "a", "c"]);
  assert.deepEqual(picked([], ["a", "b"], new Set()), []);
  assert.deepEqual(matching(["GPT-4o", "claude"], " gpt "), ["GPT-4o"]);
  assert.deepEqual(matching(["a", "b"], ""), ["a", "b"]);
});
