import assert from "node:assert/strict";
import { test } from "node:test";

import { compactMoney, count, dayAfter, days, formatIn, fromDay, millis, money, percent, relative, time, toDay, utcDay, when } from "./format.ts";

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

test("axis money, durations and shares stay short", () => {
  assert.equal(compactMoney(0), "$0");
  assert.equal(compactMoney(0.5), "$0.50");
  assert.equal(compactMoney(42.4), "$42");
  assert.equal(compactMoney(1250), "$1.3k");
  assert.equal(millis(0), "—");
  assert.equal(millis(850), "850 ms");
  assert.equal(millis(1234), "1.2 s");
  assert.equal(percent(1, 0), "—");
  assert.equal(percent(1, 400), "0.3%");
  assert.equal(percent(1, 4), "25%");
});

test("days lists every UTC day of a range", () => {
  assert.deepEqual(days("2026-02-27", "2026-03-02"), ["2026-02-27", "2026-02-28", "2026-03-01", "2026-03-02"]);
  assert.deepEqual(days("2026-03-02", "2026-03-01"), []);
});

test("picker days round-trip through local dates", () => {
  assert.equal(toDay(fromDay("2026-12-31")), "2026-12-31");
  assert.equal(fromDay("2026-01-05").getDate(), 5);
});

test("dates follow the console's language and keep the browser's region", () => {
  const now = new Date("2026-03-20T12:00:00");
  formatIn("zh", "en-US");
  assert.match(when("2026-03-01T09:30:00", now), /3月1日/);
  assert.match(relative("2026-03-20T11:58:00", now.getTime()), /分钟/);
  assert.match(time("2026-03-01T09:30:00"), /^2026\/3\/1/);
  formatIn("en", "en-GB");
  assert.match(when("2026-03-01T09:30:00", now), /1 Mar/);
  formatIn("en", "en-US");
  assert.match(when("2026-03-01T09:30:00", now), /Mar 1/);
});
