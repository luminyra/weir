import assert from "node:assert/strict";
import { test } from "node:test";

import { lines, strictest } from "./policy.ts";

test("lines reads one word a line", () => {
  assert.deepEqual(lines(" a b \n\nc\r\na b\n"), ["a b", "c"]);
  assert.deepEqual(lines(""), []);
});

test("strictest is the strongest action", () => {
  assert.equal(strictest({ word_lists: [], detectors: {} }), undefined);
  assert.equal(strictest({ word_lists: [{ name: "a", action: "log", words: ["x"] }], detectors: { email: "mask" } }), "mask");
  assert.equal(strictest({ word_lists: [{ name: "a", action: "block", words: ["x"] }], detectors: { email: "mask" } }), "block");
});
