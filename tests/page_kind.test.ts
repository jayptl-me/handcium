// A sweep that closes "empty" windows must never close a window a person just opened.
//
// 3 Dec 2026: `tidy_windows {orphans:true}` closed any unfocused single-tab window whose URL
// was not http/file. In Dia that is the start page a window parks when its last tab closes;
// in plain Chrome the same test matches a stranger's New Tab window. The rule now needs
// positive evidence: the tab must show a page this extension serves.
//
// Run with: bun test tests/page_kind.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import {
  isClosableOrphan, isEmptyShell, isWebPage, pageKind,
} from "../extension/page-kind.js";

const OURS = "chrome-extension://abcdefghijklmnop/shell.html";
const OUR_ORIGIN = "chrome-extension://abcdefghijklmnop/";

test("a real page is never empty and never closed by a sweep", () => {
  for (const url of ["http://127.0.0.1:9777/health", "https://chatgpt.com/c/1",
                     "file:///Users/x/notes.md", "HTTPS://EXAMPLE.COM/"]) {
    expect(isWebPage(url)).toBe(true);
    expect(pageKind(url, OUR_ORIGIN)).toBe("web");
    expect(isEmptyShell(url, OUR_ORIGIN)).toBe(false);
    expect(isClosableOrphan(url, OUR_ORIGIN)).toBe(false);
  }
});

test("our own shell page is provably ours, so a forgotten window holding it may close", () => {
  expect(pageKind(OURS, OUR_ORIGIN)).toBe("ours");
  expect(isClosableOrphan(OURS, OUR_ORIGIN)).toBe(true);
  expect(isEmptyShell(OURS, OUR_ORIGIN)).toBe(true);
});

test("a New Tab or about:blank is reported, never closed - a person may have just opened it", () => {
  for (const url of ["about:blank", "about:blank#dia", "chrome://newtab/",
                     "chrome://startpage", "edge://newtab/", "brave://newtab"]) {
    expect(pageKind(url, OUR_ORIGIN)).not.toBe("ours");
    expect(isClosableOrphan(url, OUR_ORIGIN)).toBe(false);
  }
});

test("an extension page that is not ours is not closable by the sweep", () => {
  const other = "chrome-extension://dia-own-extension-id/claude";
  expect(pageKind(other, OUR_ORIGIN)).toBe("other");
  expect(isClosableOrphan(other, OUR_ORIGIN, "dia")).toBe(false);
  expect(isEmptyShell(other, OUR_ORIGIN)).toBe(true);
});

test("Dia's own start-page shell is closable only when the browser says it is Dia", () => {
  const diaStart = "chrome://start-page/7FA3C0C5-2023-4E0F";
  expect(isClosableOrphan(diaStart, OUR_ORIGIN, "dia")).toBe(true);      // the 34-window pile
  expect(isClosableOrphan(diaStart, OUR_ORIGIN, "chromium")).toBe(false); // never in Chrome
  expect(isClosableOrphan(diaStart, OUR_ORIGIN, undefined)).toBe(false);
  // Even in Dia, a plain about:blank is not evidence of anything.
  expect(isClosableOrphan("about:blank", OUR_ORIGIN, "dia")).toBe(false);
});

test("another extension's id that merely starts with ours is not ours", () => {
  expect(isClosableOrphan("chrome-extension://abcdefghijklmnopqr/page.html", OUR_ORIGIN)).toBe(false);
});

test("unreadable URLs are never closable", () => {
  for (const url of ["", null, undefined, "not a url"]) {
    expect(isClosableOrphan(url, OUR_ORIGIN)).toBe(false);
    expect(isWebPage(url)).toBe(false);
  }
});

test("the negative control: the old rule WOULD have closed a New Tab window", () => {
  const oldRuleSaysEmpty = (u) => !/^(https?|file):/i.test(u || "");
  expect(oldRuleSaysEmpty("chrome://newtab/")).toBe(true);     // the hazard, stated
  expect(isClosableOrphan("chrome://newtab/", OUR_ORIGIN)).toBe(false);
  expect(oldRuleSaysEmpty("about:blank")).toBe(true);
  expect(isClosableOrphan("about:blank", OUR_ORIGIN)).toBe(false);
});

test("the sweep is wired to the predicate, not to a copy of the old regex", () => {
  const src = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");
  expect(src).toContain("from './page-kind.js'");
  // The orphan close must require the predicate's answer.
  expect(src).toMatch(/if \(o\.focused \|\| !o\.closable\) continue;/);
  // The Dia-only clause is fed the browser it detected, not a default.
  expect(src).toContain("isClosableOrphan(u, OUR_ORIGIN, browser)");
  expect(src).toContain("navigator.userAgent || '') ? 'dia' : 'chromium'");
  // Windows are born with our shell page, not about:blank, so a crash leaves evidence.
  expect(src).toContain("const SHELL_URL = chrome.runtime.getURL('shell.html');");
  expect(src.match(/url: cmd\.url \|\| SHELL_URL,/g)?.length).toBe(3);
  expect(src).toContain("url: SHELL_URL, focused: false,");
  // The one inline web regex that used to define "empty" is gone from the tidy path.
  expect(src).not.toMatch(/const empty = tabs\.every\(\(t\) => \{\s*const u = t\.url/);
});
