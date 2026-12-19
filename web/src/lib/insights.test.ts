import assert from "node:assert/strict";
import { test } from "node:test";

import { binLabel, cacheShare, durationBins, failures, heat, histogram, top } from "./insights.ts";

const rec = (created_at: string, extra: Partial<{ status: number; error_kind: string; duration_ms: number }> = {}) => ({
  created_at, status: 200, ...extra,
});

test("heat counts by local weekday from Monday and hour", () => {
  const d = new Date(2026, 11, 14, 9, 30); // a Monday
  const g = heat([rec(d.toISOString()), rec(d.toISOString()), rec("bad")]);
  assert.equal(g.length, 7);
  assert.equal(g[0][9], 2);
  assert.equal(g.flat().reduce((a, b) => a + b, 0), 2);
});

test("histogram bins by upper bound, ignoring zero", () => {
  assert.deepEqual(histogram([0, 500, 501, 90000]), [1, 1, 0, 0, 0, 0, 0, 0, 1]);
  assert.equal(binLabel(durationBins, 0), "≤0.5s");
  assert.equal(binLabel(durationBins, durationBins.length - 1), ">60s");
});

test("failures count by kind, busiest first", () => {
  const f = failures([rec("x"), rec("x", { status: 502, error_kind: "upstream" }), rec("x", { status: 429, error_kind: "rate_limit" }), rec("x", { status: 502, error_kind: "upstream" }), rec("x", { status: 500 })]);
  assert.deepEqual(f, [{ kind: "upstream", count: 2 }, { kind: "500", count: 1 }, { kind: "rate_limit", count: 1 }]);
});

test("cache share and top", () => {
  assert.equal(cacheShare(0, 0), undefined);
  assert.equal(cacheShare(75, 25), 0.25);
  const t = top([{ k: "a", value: 5 }, { k: "b", value: 3 }, { k: "c", value: 2 }, { k: "d", value: 1 }], 3, (value) => ({ k: "other", value }));
  assert.deepEqual(t, [{ k: "a", value: 5 }, { k: "b", value: 3 }, { k: "other", value: 3 }]);
});
