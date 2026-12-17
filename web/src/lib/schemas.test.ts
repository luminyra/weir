import assert from "node:assert/strict";
import { test } from "node:test";

import { decimal, json, list, required, whole } from "./schemas.ts";

test("whole numbers are optional and bounded", () => {
  assert.equal(whole().parse(""), undefined);
  assert.equal(whole().parse(" 42 "), 42);
  assert.equal(whole(128).safeParse("129").success, false);
  assert.equal(whole().safeParse("1.5").success, false);
  assert.equal(whole().safeParse("-1").success, false);
});

test("decimals stay strings", () => {
  assert.equal(decimal.parse("0.15"), "0.15");
  assert.equal(decimal.parse(""), "");
  assert.equal(decimal.safeParse("1e3").success, false);
});

test("json parses or says why not", () => {
  assert.deepEqual(json.parse('{"a": [1]}'), { a: [1] });
  assert.equal(json.safeParse("{").success, false);
});

test("lists and required text", () => {
  assert.deepEqual(list.parse(" sonnet, gpt-* ,, "), ["sonnet", "gpt-*"]);
  assert.equal(required.safeParse("  ").success, false);
  assert.equal(required.parse(" a "), "a");
});
