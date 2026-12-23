import assert from "node:assert/strict";
import { test } from "node:test";

import { readProblem, readRefusal } from "./problems.ts";

test("a problem is known by what the service writes", () => {
  const known = (raw: string) => {
    const { known, name, target } = readProblem(raw);
    return [known, name, target];
  };
  assert.deepEqual(known("route cellar: target llama/llama-4 names no usable provider"), ["target", "cellar", "llama/llama-4"]);
  assert.deepEqual(known("route a: route a is nested in itself; its route targets are left out"), ["nesting", "a", undefined]);
  assert.deepEqual(known("provider x: proxy: parse: bad port"), ["proxy", "x", undefined]);
  assert.deepEqual(known("provider x: no endpoint"), ["provider", "x", undefined]);
  assert.deepEqual(known("content policy Reading room: bad pattern; requests under it are refused"), ["policy", "Reading room", undefined]);
  assert.deepEqual(known("something new"), [undefined, undefined, undefined]);
});

test("a refusal is told by the vendor's answer", () => {
  assert.deepEqual(["401 invalid x-api-key: the credential was refused", "402 insufficient balance", "403 forbidden", "dial tcp: i/o timeout", "500 oops", undefined].map(readRefusal), ["key", "money", "access", "unreachable", "failing", "failing"]);
});
