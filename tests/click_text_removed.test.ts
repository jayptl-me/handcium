// Static check confirming the dead `click_text` command has been removed from
// extension/background.js and internal/bridge/client.go while active `click`
// and `fill` handlers remain intact.
//
// Run with: bun test tests/click_text_removed.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";

const BACKGROUND = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");
const BRIDGE_CLIENT = readFileSync(new URL("../internal/bridge/client.go", import.meta.url), "utf8");

test("click_text handler and comment reference are removed from background.js", () => {
  expect(BACKGROUND).not.toContain("click_text");
});

test("click_text is removed from bridge CLI usage text", () => {
  expect(BRIDGE_CLIENT).not.toContain("click_text");
});

test("active click and fill handlers remain intact in background.js", () => {
  expect(BACKGROUND).toContain("case 'click': {");
  expect(BACKGROUND).toContain("case 'fill': {");
});
