import assert from "node:assert/strict";
import { test } from "node:test";

import { fromRows, parseValue, showValue, toRows } from "./kv.ts";
import { fromQuotaDraft, toQuotaDraft, validateQuota } from "./quota.ts";
import { blankRule, fromDraft, rules, templates, toDraft, validateRules } from "./rewrite.ts";

test("values read as what they look like and write back the same", () => {
  assert.equal(parseValue("0.7"), 0.7);
  assert.equal(parseValue("true"), true);
  assert.deepEqual(parseValue('{"type":"enabled"}'), { type: "enabled" });
  assert.equal(parseValue("core"), "core");
  for (const v of ["core", "7", "true", 7, false, { a: [1] }]) assert.deepEqual(parseValue(showValue(v)), v);
  assert.deepEqual(fromRows(toRows({ temperature: 0.7, team: "core", n: "7" }, true), true), { temperature: 0.7, team: "core", n: "7" });
});

test("a rewrite rule round-trips through the form, unknown members kept", () => {
  const rule = { models: ["claude-*"], dialects: ["anthropic"], remove: ["service_tier"], default: { temperature: 0.7 }, set: { thinking: { type: "enabled", budget_tokens: 8000 } }, cap: { max_tokens: 32000 }, headers: { "X-Team": "core" }, auto_cache: false, future: 1 };
  assert.deepEqual(fromDraft(toDraft(rule)), rule);
  assert.deepEqual(toDraft(rule).shown, ["remove", "default", "set", "cap", "headers", "autoCache"]);
});

test("rules that change nothing are dropped", () => {
  assert.deepEqual(rules([toDraft({ models: ["x"] }), toDraft({ cap: { max_tokens: 10 } })]), [{ cap: { max_tokens: 10 } }]);
});

test("a quota source round-trips, and the preset's is null", () => {
  const q = { kind: "json", url: "https://r.example/v1/usage", auth: "x-api-key", balance: "balance", currency: "USD", low_balance: 5, interval: "5m", windows: [{ name: "5h", used: "a.used", limit: "a.limit", reset: "a.reset", unit: "%" }, { name: "week", remaining: "b.left", limit: "b.limit" }] };
  assert.deepEqual(fromQuotaDraft(toQuotaDraft(q)), q);
  assert.equal(fromQuotaDraft(toQuotaDraft(null)), null);
  assert.deepEqual(fromQuotaDraft(toQuotaDraft({ kind: "off" })), { kind: "off" });
  assert.deepEqual(fromQuotaDraft(toQuotaDraft({ kind: "minimax", low_balance: 0 })), { kind: "minimax", low_balance: 0 });
});

import { blankTier, fromPriceDraft, toPriceDraft, validatePrice } from "./price.ts";

test("a price round-trips through the form, tiers and service tiers included", () => {
  const price = {
    rates: { input_tokens: "3", output_tokens: "15", cache_read_tokens: "0.3", web_search_calls: "10000" },
    tiers: [{ above: 200000, rates: { input_tokens: "6", output_tokens: "22.5" } }, { on: ["input_tokens"], above: 1000, rates: { input_tokens: "4" } }],
    service_tiers: { batch: { rates: { input_tokens: "1.5" }, factor: "0.5" }, priority: { tiers: [{ above: 5, rates: { output_tokens: "30" } }] } },
  };
  assert.deepEqual(fromPriceDraft(toPriceDraft(price)), price);
  assert.equal(fromPriceDraft(toPriceDraft(undefined)), undefined);
});

import { csv } from "./csv.ts";

test("csv quotes what needs quoting and starts with a BOM", () => {
  assert.equal(csv(["a", "b"], [["x,y", 'say "hi"'], [1, "plain"]]), '\uFEFFa,b\r\n"x,y","say ""hi"""\r\n1,plain\r\n');
});

test("csv writes text that would run as a formula as text, and numbers as they are", () => {
  assert.equal(csv(["n"], [['=HYPERLINK("x")'], ["+1"], ["-2"], ["@SUM(A1)"], ["\tx"], [-3], ["a=b"]]), "\uFEFFn\r\n\"'=HYPERLINK(\"\"x\"\")\"\r\n'+1\r\n'-2\r\n'@SUM(A1)\r\n'\tx\r\n-3\r\na=b\r\n");
  assert.equal(csv(["n"], [["\rx"]]), "\uFEFFn\r\n\"'\rx\"\r\n");
});

test("rows and rules carry ids that stay out of what is sent", () => {
  const rows = toRows({ a: 1, b: 2 });
  assert.ok(rows[0].id && rows[1].id && rows[0].id !== rows[1].id);
  assert.deepEqual(fromRows(rows), { a: "1", b: "2" });
  const a = toDraft({ cap: { max_tokens: 1 } });
  assert.notEqual(a.id, blankRule().id);
  assert.ok(!("id" in fromDraft(a)));
  assert.deepEqual(rules([a, templates.capTokens()]), [{ cap: { max_tokens: 1 } }, { cap: { max_tokens: 32000 } }]);
  const q = toQuotaDraft({ kind: "json", windows: [{ name: "5h", used: "u", limit: "l" }] });
  assert.ok(q.windows[0].id);
  assert.deepEqual(fromQuotaDraft(q), { kind: "json", windows: [{ name: "5h", used: "u", limit: "l" }] });
});

test("caps need a number of 0 or more; empty and wrong ones are not sent", () => {
  const d = { ...blankRule(), cap: [{ id: "e", key: "max_tokens", value: "" }, { id: "x", key: "max_completion_tokens", value: "lots" }, { id: "n", key: "n", value: "-1" }, { id: "k", key: "", value: "" }, { id: "ok", key: "top_k", value: " 32000 " }] };
  assert.deepEqual(validateRules([d]), { e: "forms.required", x: "forms.nonNegative", n: "forms.nonNegative" });
  assert.deepEqual(fromDraft(d), { cap: { top_k: 32000 } });
  assert.deepEqual(validateRules([toDraft({ cap: { max_tokens: 0.5 } }), templates.thinking()]), {});
});

test("a quota source's interval is a duration and its low balance an amount", () => {
  const q = toQuotaDraft({ kind: "deepseek" });
  assert.deepEqual(validateQuota({ ...q, interval: "1h30m", lowBalance: "5.5" }), {});
  assert.deepEqual(validateQuota({ ...q, interval: "10 minutes", lowBalance: "five" }), { interval: "forms.duration", lowBalance: "forms.decimal" });
  assert.deepEqual(validateQuota({ ...toQuotaDraft(null), interval: "x" }), {});
  assert.equal(fromQuotaDraft({ ...q, lowBalance: "five" })?.low_balance, undefined);
});

test("a price tier needs a number to start above", () => {
  const d = toPriceDraft({ rates: { input_tokens: "1" } });
  d.tiers = [{ above: "", on: "", rates: [{ key: "input_tokens", value: "2" }] }, { above: "lots", on: "", rates: [{ key: "input_tokens", value: "2" }] }, blankTier()];
  d.serviceTiers = [{ name: "batch", factor: "half", rates: [], tiers: [] }];
  assert.deepEqual(validatePrice(d), { "tiers.0.above": "forms.required", "tiers.1.above": "forms.nonNegative", "serviceTiers.0.factor": "forms.decimal" });
  assert.deepEqual(fromPriceDraft({ ...d, serviceTiers: [] }), { rates: { input_tokens: "1" } });
});
