import assert from "node:assert/strict";
import { test } from "node:test";

import { moved, serverBody, type ServerForm, serverName } from "./mcp.ts";

const form: ServerForm = { name: "docs", description: "", url: "https://a.example.com/mcp", credentials: "keep", token: "t", headers: { "X-Team": "a" }, timeout: 5, max_result: undefined, rpm: undefined, log_arguments: false };
const server = { id: "1", name: "docs", url: "https://a.example.com/mcp", enabled: true, has_token: true, timeout_ms: 0, max_result_bytes: 0, rpm: 0, log_arguments: false, created_at: "", updated_at: "" };

test("serverName takes what weir takes", () => {
  for (const ok of ["a", "docs", "docs-2"]) assert.ok(serverName.test(ok), ok);
  for (const bad of ["", "Docs", "a_b", "-a", "a-", "a".repeat(33)]) assert.ok(!serverName.test(bad), bad);
});

test("serverBody leaves the credentials out unless they are replaced", () => {
  const created = serverBody(form);
  assert.equal(created.token, "t");
  assert.equal(created.timeout_ms, 5000);
  assert.equal(created.max_result_bytes, 0);
  assert.ok(!("token" in serverBody(form, server)) && !("headers" in serverBody(form, server)));
  assert.deepEqual(serverBody({ ...form, credentials: "replace", token: "", headers: {} }, server).headers, {});
});

test("moved tells another host from another path", () => {
  assert.equal(moved(server, "https://a.example.com/v2"), false);
  assert.equal(moved(server, "https://b.example.com/mcp"), true);
  assert.equal(moved(server, "https://"), false);
  assert.equal(moved({ ...server, has_token: false }, "https://b.example.com/mcp"), false);
  assert.equal(moved(undefined, "https://b.example.com/mcp"), false);
});
