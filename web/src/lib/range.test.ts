import assert from "node:assert/strict";
import { test } from "node:test";

import { fromOf, presetOf } from "./range.ts";

const now = new Date("2026-12-17T08:00:00Z");

test("a range ending today is a preset", () => {
  assert.equal(presetOf({}, now), 30);
  assert.equal(presetOf({ from: fromOf(7, now) }, now), 7);
  assert.equal(presetOf({ from: "2026-09-19", to: "2026-12-17" }, now), 90);
});

test("any other range is not", () => {
  assert.equal(presetOf({ from: "2026-12-01" }, now), undefined);
  assert.equal(presetOf({ from: fromOf(7, now), to: "2026-12-16" }, now), undefined);
});
