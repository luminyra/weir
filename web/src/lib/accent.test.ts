import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { accents, defaultAccent, readAccent } from "./accent.ts";

test("a picked color is kept, and an earlier default gives way to blue", () => {
  assert.equal(readAccent(null, null), "blue");
  assert.equal(readAccent(null, "butter"), "blue");
  assert.equal(readAccent(null, "ocean"), "blue");
  assert.equal(readAccent(null, "violet"), "violet");
  assert.equal(readAccent("butter", "violet"), "butter");
  assert.equal(readAccent("nonsense", "nonsense"), "blue");
});

test("every color but the default is a preset of styles.css with a swatch", () => {
  const css = readFileSync(new URL("../styles.css", import.meta.url), "utf8");
  for (const a of accents) {
    assert.ok(css.includes(`[data-swatch="${a}"]`), a);
    if (a !== defaultAccent) assert.ok(css.includes(`:root[data-accent="${a}"]`), a);
  }
});
