import assert from "node:assert/strict";
import { test } from "node:test";

import { count, dayAfter, money, utcDay } from "./format.ts";

test("money shows dollars, with more digits below one", () => {
  assert.equal(money("12.5"), "$12.50");
  assert.equal(money("0.0123"), "$0.0123");
  assert.equal(money(undefined), "—");
  assert.equal(money("x"), "x");
});

test("count abbreviates large numbers", () => {
  assert.equal(count(999), "999");
  assert.equal(count(12_300), "12.3k");
  assert.equal(count(4_200_000), "4.2M");
});

test("days are UTC, as weir groups usage", () => {
  const now = new Date("2026-03-01T01:00:00Z");
  assert.equal(utcDay(0, now), "2026-03-01");
  assert.equal(utcDay(1, now), "2026-02-28");
  assert.equal(dayAfter("2026-12-31"), "2027-01-01");
});
