import assert from "node:assert/strict";
import { test } from "node:test";

import type { UsageRow } from "./api.ts";
import { before, pivot, slots, spread, sums, unusual } from "./series.ts";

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

test("before is as many days as the range has, and ends the day before it", () => {
  assert.deepEqual(before("2026-12-11", "2026-12-24"), { from: "2026-11-27", to: "2026-12-10", days: 14 });
  assert.deepEqual(before("2026-03-01", "2026-03-01"), { from: "2026-02-28", to: "2026-02-28", days: 1 });
});

test("sums weighs a day's median by its requests, and leaves out days without one", () => {
  const rows = [{ ...row("d1", "a", 1), duration_p50_ms: 100 }, { ...row("d2", "a", 3), duration_p50_ms: 200, errors: 1 }, row("d3", "a", 5)];
  assert.deepEqual(sums(rows), { requests: 9, errors: 1, cost: 9, median: 175 });
  assert.equal(sums([]).median, 0);
});

test("spread keeps each name's color whatever else is there, and gathers the seventh in other", () => {
  const slot = slots(["a", "b", "c", "d", "e", "f", "g"]);
  const p = spread([row("d1", "c", 5), row("d1", "g", 2), row("d2", "gone", 1), row("d9", "a", 4)], ["d1", "d2"], (r) => r.requests, slot);
  assert.deepEqual(p.keys.map((k) => k.label), ["a", "c"]);
  assert.deepEqual(p.slot, [0, 2]);
  assert.equal(p.other, true);
  assert.deepEqual(p.rows, [
    { x: "d1", s0: 0, s1: 5, other: 2 },
    { x: "d2", s0: 0, s1: 0, other: 1 },
  ]);
});
