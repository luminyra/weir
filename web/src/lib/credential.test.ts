import assert from "node:assert/strict";
import { test } from "node:test";

import { amount, capShare, duration, isAmount, isDuration, isRate, rate, rateLabel } from "./credential.ts";

test("price rates are positive, bounded and at most three decimals", () => {
  for (const ok of ["1", "0.5", ".25", "0.001", "1000", "2.", " 1.5 "]) assert.equal(isRate(ok), true, ok);
  for (const bad of ["0", "0.000", "-1", "1000.001", "0.0005", "1e2", "", "abc", "1,5"]) assert.equal(isRate(bad), false, bad);
  assert.equal(rate.parse(""), "");
  assert.equal(rate.parse(" 0.5 "), "0.5");
  assert.equal(rate.safeParse("0").success, false);
});

test("rate labels default to 1×", () => {
  assert.equal(rateLabel(undefined), "1×");
  assert.equal(rateLabel(""), "1×");
  assert.equal(rateLabel("0.50"), "0.5×");
  assert.equal(rateLabel("2"), "2×");
});

test("amounts are positive decimals", () => {
  for (const ok of ["10", "0.5", "100.25", ".5"]) assert.equal(isAmount(ok), true, ok);
  for (const bad of ["0", "0.0", "-5", "1e3", "", "$5"]) assert.equal(isAmount(bad), false, bad);
  assert.equal(amount.parse(""), "");
  assert.equal(amount.safeParse("0").success, false);
});

test("durations read as weir reads them", () => {
  for (const ok of ["5h", "30m", "1h30m", "90s", "1.5h", "500ms"]) assert.equal(isDuration(ok), true, ok);
  for (const bad of ["0h", "0h0m", "5", "h", "5d", "day", "-1h", "1 h", ""]) assert.equal(isDuration(bad), false, bad);
  assert.equal(duration.parse(""), "");
  assert.equal(duration.safeParse("5x").success, false);
});

test("cap share", () => {
  assert.equal(capShare("5", "10"), 0.5);
  assert.equal(capShare(undefined, "10"), 0);
  assert.equal(capShare("12", "10"), 1.2);
  assert.equal(capShare("1", "0"), 0);
});
