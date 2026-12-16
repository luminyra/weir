import assert from "node:assert/strict";
import { test } from "node:test";

import type { UsageRow } from "./api.ts";
import { pivot } from "./series.ts";

const row = (day: string, split: string, requests: number): UsageRow => ({
  group: day, split, requests, errors: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, output_tokens: 0,
  cost: String(requests), ttft_p50_ms: 0, duration_p50_ms: 0, duration_p95_ms: 0,
});

test("pivot keeps the busiest values and folds the rest into other", () => {
  const p = pivot([row("d1", "a", 5), row("d1", "b", 3), row("d2", "c", 1), row("d2", "a", 2)], ["d1", "d2", "d3"], (r) => r.requests, 2);
  assert.deepEqual(p.keys.map((k) => k.key), ["s:a", "s:b"]);
  assert.equal(p.other, true);
  assert.deepEqual(p.rows, [
    { x: "d1", "s:a": 5, "s:b": 3, other: 0 },
    { x: "d2", "s:a": 2, "s:b": 0, other: 1 },
    { x: "d3", "s:a": 0, "s:b": 0, other: 0 },
  ]);
});
