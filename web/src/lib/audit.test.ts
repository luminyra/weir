import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { actions, changes, resources } from "./audit.ts";

test("fields set without a value are apart from those with one", () => {
  assert.deepEqual(changes("update", { credential_changed: true, name: "relay", set_disabled: true, set_url: true }), { set: ["credential", "disabled", "url"], values: [["name", "relay"]] });
  assert.deepEqual(changes("update", { label: "main", secret_changed: false }), { set: [], values: [["label", "main"]] });
});

test("an update keeps what was turned off, and shows first what it was of and what it was before", () => {
  assert.deepEqual(changes("update", { disabled: false, project_id: null, rpm: 0, previous_member_id: "m-1", name: "ci", revision: 7 }).values, [["name", "ci"], ["previous_member_id", "m-1"], ["disabled", false], ["rpm", 0]]);
});

test("what a thing was made without is left out", () => {
  assert.deepEqual(changes("create", { admin: false, max_concurrency: 0, name: "ci", allowed: [] }).values, [["name", "ci"], ["allowed", []]]);
  assert.deepEqual(changes("delete", undefined), { set: [], values: [] });
});

test("every action and resource of the filters has a name", () => {
  for (const lang of ["en", "zh"]) {
    const { audit } = JSON.parse(readFileSync(new URL(`../locales/${lang}.json`, import.meta.url), "utf8"));
    for (const a of actions) assert.ok(audit.actions[a], `${a} in ${lang}`);
    for (const r of resources) assert.ok(audit.resources[r], `${r} in ${lang}`);
  }
});
