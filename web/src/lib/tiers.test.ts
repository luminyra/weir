import assert from "node:assert/strict";
import { test } from "node:test";

import { aims } from "./tiers.ts";

const seen = (strategy: string, targets: { model: string; priority?: number; weight?: number }[]) => aims({ strategy, targets }).map((a) => [a.target.model, a.turn, a.share]);

test("by priority the highest goes first and the rest wait", () => {
  assert.deepEqual(seen("priority", [{ model: "a" }, { model: "b", priority: 5 }, { model: "c", priority: 9, weight: 1 }, { model: "d", priority: 9, weight: 3 }]), [
    ["d", 0, 0.75],
    ["c", 0, 0.25],
    ["b", 1, 1],
    ["a", 2, 1],
  ]);
});

test("by weight all share, and priorities say nothing", () => {
  assert.deepEqual(seen("weighted", [{ model: "a", priority: 1 }, { model: "b", priority: 2, weight: 3 }]), [
    ["b", 0, 0.75],
    ["a", 0, 0.25],
  ]);
});

test("a strategy that measures has no shares to tell", () => {
  assert.deepEqual(seen("fastest", [{ model: "a", weight: 3 }, { model: "b" }]), [
    ["a", 0, undefined],
    ["b", 0, undefined],
  ]);
});
