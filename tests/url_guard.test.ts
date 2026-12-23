// Unit and wiring tests for extension/url-guard.js.
// Run with: bun test tests/url_guard.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import {
  isAttachableTabUrl,
  isListableTabUrl,
  tabAddress,
  validateWebUrl,
} from "../extension/url-guard.js";

const OUR_ORIGIN = "chrome-extension://abcdefghijklmnop/";
const SHELL_URL = `${OUR_ORIGIN}shell.html`;
const BACKGROUND = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");

test("validateWebUrl accepts valid http and https URLs", () => {
  expect(validateWebUrl("https://example.com", "create_tab")).toBe("https://example.com/");
  expect(validateWebUrl("http://127.0.0.1:9777/health?x=1#top", "navigate"))
    .toBe("http://127.0.0.1:9777/health?x=1#top");
  expect(validateWebUrl("HTTPS://EXAMPLE.COM/path", "tab_go")).toBe("https://example.com/path");
  expect(validateWebUrl("  https://example.com/trimmed  ", "claim"))
    .toBe("https://example.com/trimmed");
});

test("validateWebUrl rejects non-web schemes and malformed URLs", () => {
  const disallowed = [
    "file:///etc/passwd",
    "FILE:///home/user/secret.txt",
    "javascript:alert(1)",
    "data:text/html,<h1>hi</h1>",
    "chrome://settings/",
    "chrome://extensions/",
    SHELL_URL,
    "chrome-extension://otherext/page.html",
    "about:blank",
    "about:srcdoc",
    "ftp://example.com/file.txt",
    "blob:https://example.com/1234",
    "",
    "   ",
    "not a url",
    "http://",
    "https:///",
    "http://:8080/path",
    null,
    undefined,
    123,
  ];
  for (const bad of disallowed) {
    expect(() => validateWebUrl(bad as any, "create_tab")).toThrow(/create_tab/);
  }
});

test("isListableTabUrl allows http/https by default and file: only with allowFile opt-in", () => {
  expect(isListableTabUrl("http://localhost:3000/")).toBe(true);
  expect(isListableTabUrl("https://example.com/page")).toBe(true);
  expect(isListableTabUrl("HTTPS://EXAMPLE.COM/")).toBe(true);

  expect(isListableTabUrl("file:///home/user/notes.html")).toBe(false);
  expect(isListableTabUrl("file:///home/user/notes.html", {})).toBe(false);
  expect(isListableTabUrl("file:///home/user/notes.html", { allowFile: false })).toBe(false);
  expect(isListableTabUrl("file:///home/user/notes.html", { allowFile: "true" as any })).toBe(false);
  expect(isListableTabUrl("file:///home/user/notes.html", { allowFile: true })).toBe(true);

  for (const url of [
    SHELL_URL,
    "about:blank",
    "about:srcdoc",
    "chrome://settings/",
    "chrome-extension://other/page.html",
    "javascript:alert(1)",
    "data:text/html,hi",
    "",
    null,
    undefined,
    "not a url",
  ]) {
    expect(isListableTabUrl(url as any)).toBe(false);
    expect(isListableTabUrl(url as any, { allowFile: true })).toBe(false);
  }
});

test("isAttachableTabUrl allows web URLs, SHELL_URL, and about:blank, and gates file: on allowFile", () => {
  // Web URLs
  expect(isAttachableTabUrl("http://127.0.0.1:9777/health", OUR_ORIGIN)).toBe(true);
  expect(isAttachableTabUrl("https://chatgpt.com/c/1", OUR_ORIGIN)).toBe(true);

  // Empty tab placeholders
  expect(isAttachableTabUrl(SHELL_URL, OUR_ORIGIN)).toBe(true);
  expect(isAttachableTabUrl(`${SHELL_URL}?t=1`, OUR_ORIGIN)).toBe(true);
  expect(isAttachableTabUrl(`${SHELL_URL}#init`, OUR_ORIGIN)).toBe(true);
  expect(isAttachableTabUrl("about:blank", OUR_ORIGIN)).toBe(true);
  expect(isAttachableTabUrl("about:blank#dia", OUR_ORIGIN)).toBe(true);
  expect(isAttachableTabUrl("ABOUT:BLANK", OUR_ORIGIN)).toBe(true);

  // file: requires explicit allowFile: true
  expect(isAttachableTabUrl("file:///home/user/doc.html", OUR_ORIGIN)).toBe(false);
  expect(isAttachableTabUrl("file:///home/user/doc.html", OUR_ORIGIN, { allowFile: false })).toBe(false);
  expect(isAttachableTabUrl("file:///home/user/doc.html", OUR_ORIGIN, { allowFile: true })).toBe(true);

  // Rejected schemes and non-placeholder extension/about URLs
  for (const url of [
    "about:srcdoc",
    "about:settings",
    "chrome://extensions/",
    "chrome://start-page/7FA3C0C5",
    `${OUR_ORIGIN}other.html`,
    `${OUR_ORIGIN}shell.html.evil`,
    "chrome-extension://abcdefghijklmnopqr/shell.html",
    "chrome-extension://other-extension/shell.html",
    "javascript:alert(1)",
    "data:text/html,<h1>x</h1>",
    "ftp://example.com/",
    "",
    null,
    undefined,
    "not a url",
  ]) {
    expect(isAttachableTabUrl(url as any, OUR_ORIGIN)).toBe(false);
    expect(isAttachableTabUrl(url as any, OUR_ORIGIN, { allowFile: true })).toBe(false);
  }
});

test("wiring: background.js uses url-guard helpers across navigation, listing, and attach", () => {
  expect(BACKGROUND).toContain("from './url-guard.js'");
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-11-per-tab-cdp-state'");

  // Inline scheme regexes are replaced by url-guard helpers.
  expect(BACKGROUND).not.toContain("/^(https?|file|about):/i");
  expect(BACKGROUND).not.toContain("/^(https?|file):/i");

  // All six navigation/window/tab-creation handlers validate caller URLs.
  expect(BACKGROUND).toContain("validateWebUrl(cmd.url, 'claim')");
  expect(BACKGROUND).toContain("validateWebUrl(cmd.url, 'ensure_window')");
  expect(BACKGROUND).toContain("validateWebUrl(cmd.url, 'new_window')");
  expect(BACKGROUND).toContain("validateWebUrl(cmd.url, 'create_tab')");
  expect(BACKGROUND).toContain("validateWebUrl(cmd.url, 'tab_go')");
  expect(BACKGROUND).toContain("validateWebUrl(cmd.url, 'navigate')");

  // Listing and attach use the guard helpers with explicit allowFile opt-in.
  expect(BACKGROUND).toContain("isAttachableTabUrl(url, OUR_ORIGIN, opts)");
  expect(BACKGROUND).toContain("isListableTabUrl(t.url, { allowFile })");
  expect(BACKGROUND).toContain("await attach(tabId, verifyOwner ? cmd.agent : null, { force: !verifyOwner && cmd.force === true, allowFile })");
  expect(BACKGROUND).toContain("await attach(cmd.tabId, verifyOwner ? cmd.agent : null, { allowFile: cmd.allowFile === true })");
});

test("a tab that is still loading counts as the page it is loading", () => {
  expect(tabAddress({ url: "", pendingUrl: "https://slow.example/" })).toBe("https://slow.example/");
  expect(tabAddress({ url: "https://here.example/", pendingUrl: "https://next.example/" })).toBe("https://here.example/");
  expect(tabAddress({ url: "" })).toBe("");
  expect(isAttachableTabUrl(tabAddress({ url: "", pendingUrl: "chrome://settings/" }), OUR_ORIGIN)).toBe(false);
  const attach = BACKGROUND.slice(BACKGROUND.indexOf("async function attach("), BACKGROUND.indexOf("function clearAttachment("));
  expect(attach).toContain("const url = tabAddress(tab);");
  expect(attach).toContain("isAttachableTabUrl(url, OUR_ORIGIN, opts)");
});
