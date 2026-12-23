import assert from "node:assert/strict";
import { test } from "node:test";

import type { UsageRow } from "./api.ts";
import { pivot, unusual } from "./series.ts";

const row = (day: string, split: string, requests: number): UsageRow => ({
  group: day, split, requests, errors: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, output_tokens: 0,
  cost: String(requests), ttft_p50_ms: 0, duration_p50_ms: 0, duration_p95_ms: 0,
});

test("pivot keeps the busiest values and folds the rest into other", () => {
  const p = pivot([row("d1", "a", 5), row("d1", "b", 3), row("d2", "c", 1), row("d2", "a", 2)], ["d1", "d2", "d3"], (r) => r.requests, 2);
  assert.deepEqual(p.keys.map((k) => k.key), ["s0", "s1"]);
  assert.equal(p.other, true);
  assert.deepEqual(p.rows, [
    { x: "d1", s0: 5, s1: 3, other: 0 },
    { x: "d2", s0: 2, s1: 0, other: 1 },
    { x: "d3", s0: 0, s1: 0, other: 0 },
  ]);
});

test("unusual is a day far over the others, once there are enough", () => {
  assert.equal(unusual([1, 1, 1, 1, 1, 9]), Infinity);
  const high = unusual([1, 1, 1, 1, 1, 1, 1, 1, 0, 9]);
  assert.ok(high > 1 && high < 9);
});
