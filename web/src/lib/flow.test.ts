import assert from "node:assert/strict";
import { test } from "node:test";

import type { UsageRow } from "./api.ts";
import { buildFlow, other } from "./flow.ts";

const row = (group: string, split: string, requests: number, errors = 0): UsageRow => ({
  group,
  split,
  requests,
  errors,
  input_tokens: 0,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  output_tokens: 0,
  cost: "0",
  ttft_p50_ms: 0,
  duration_p50_ms: 0,
  duration_p95_ms: 0,
});

const names = { application: (id: string) => `app ${id}`, route: (r: string) => r, provider: (p: string) => p || "not served", other: "Other" };

test("the flow joins applications, routes and providers", () => {
  const f = buildFlow([row("a", "sonnet", 80, 2), row("b", "sonnet", 20), row("b", "gpt", 50)], [row("sonnet", "anthropic", 95, 1), row("sonnet", "", 5, 5), row("gpt", "openai", 50)], names, (p) => (p === "openai" ? "off" : "ok"));
  assert.equal(f.total, 150);
  const byId = new Map(f.nodes.map((n) => [n.id, n]));
  assert.equal(byId.get("1:sonnet")?.requests, 100);
  assert.equal(byId.get("2:")?.state, "unserved");
  assert.equal(byId.get("2:")?.label, "not served");
  assert.equal(byId.get("2:openai")?.state, "off");
  assert.equal(f.links.length, 6);
  assert.deepEqual(f.nodes.filter((n) => n.column === 2).map((n) => n.key), ["anthropic", "openai", ""]);
});

test("quiet nodes fold into other", () => {
  const f = buildFlow([row("a", "r1", 50), row("a", "r2", 40), row("a", "r3", 3), row("a", "r4", 2)], [], names, undefined, [5, 2, 6]);
  const routes = f.nodes.filter((n) => n.column === 1);
  assert.deepEqual(routes.map((n) => n.key).sort(), ["r1", "r2", other].sort());
  assert.equal(routes.find((n) => n.key === other)?.requests, 5);
});

test("providers that are off and unserved requests keep their own node", () => {
  const f = buildFlow([], [row("r", "a", 90), row("r", "b", 80), row("r", "c", 70), row("r", "d", 3), row("r", "", 2)], names, (p) => (p === "d" ? "off" : "ok"), [5, 7, 2]);
  const keys = f.nodes.filter((n) => n.column === 2).map((n) => n.key);
  assert.ok(keys.includes("d") && keys.includes(""), keys.join());
});
