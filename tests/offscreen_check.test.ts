// Static wiring check for the MV3 offscreen document existence check in extension/background.js.
// chrome.offscreen.hasDocument() is deprecated in favour of chrome.runtime.getContexts(), with a
// clients.matchAll() fallback only for Chromium < 116 where getContexts is unavailable.
//
// Run with: bun test tests/offscreen_check.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";

const SRC = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");

test("background.js no longer calls deprecated chrome.offscreen.hasDocument()", () => {
  expect(SRC).not.toContain("chrome.offscreen.hasDocument");
  expect(SRC).not.toMatch(/\bhasDocument\s*\(/);
});

test("background.js checks for offscreen.html via chrome.runtime.getContexts()", () => {
  expect(SRC).toContain("chrome.runtime.getURL('offscreen.html')");
  expect(SRC).toContain("typeof chrome.runtime.getContexts === 'function'");
  expect(SRC).toContain("await chrome.runtime.getContexts({");
  expect(SRC).toContain("contextTypes: ['OFFSCREEN_DOCUMENT']");
  expect(SRC).toContain("documentUrls: [offscreenUrl]");
});

test("background.js falls back to clients.matchAll() when getContexts is unavailable without swallowing errors", () => {
  expect(SRC).toContain("await clients.matchAll()");
  expect(SRC).toContain("c.url === offscreenUrl");
  expect(SRC).not.toMatch(/getContexts\([^)]*\)[\s\S]{0,60}\.catch\(\s*\(\)\s*=>\s*false\s*\)/);
  expect(SRC).not.toMatch(/matchAll\(\)[\s\S]{0,60}\.catch\(\s*\(\)\s*=>\s*false\s*\)/);
});

test("offscreen document creation and teardown remain wired", () => {
  expect(SRC).toContain("await chrome.offscreen.createDocument({");
  expect(SRC).toContain("await chrome.offscreen.closeDocument()");
});
