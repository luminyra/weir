import assert from "node:assert/strict";
import { test } from "node:test";

import { initials, squareCrop } from "./avatar.ts";

test("squareCrop", () => {
  assert.deepEqual(squareCrop(400, 300), { x: 50, y: 0, side: 300 });
  assert.deepEqual(squareCrop(300, 500), { x: 0, y: 100, side: 300 });
  assert.deepEqual(squareCrop(64, 64), { x: 0, y: 0, side: 64 });
});

test("initials", () => {
  assert.equal(initials("alice"), "A");
  assert.equal(initials("Ada Lovelace"), "AL");
  assert.equal(initials("ops.team"), "OT");
  assert.equal(initials("张三"), "张");
  assert.equal(initials("  "), "?");
});
