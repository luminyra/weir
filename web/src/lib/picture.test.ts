import assert from "node:assert/strict";
import { test } from "node:test";

import { squareCrop } from "./picture.ts";

test("squareCrop", () => {
  assert.deepEqual(squareCrop(400, 300), { x: 50, y: 0, side: 300 });
  assert.deepEqual(squareCrop(300, 500), { x: 0, y: 100, side: 300 });
  assert.deepEqual(squareCrop(64, 64), { x: 0, y: 0, side: 64 });
});
