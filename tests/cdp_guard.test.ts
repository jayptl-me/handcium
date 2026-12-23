// Unit and wiring tests for extension/cdp-guard.js and extension/background.js.
// Run with: bun test tests/cdp_guard.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  ALLOWED_CDP_METHODS,
  isAllowedCdpMethod,
  cdpMethodRefusal,
  cookieTabRefusal,
  cookieDomainRefusal,
  cookieValuesForExport,
} from "../extension/cdp-guard.js";

const ROOT = join(import.meta.dir, "..");
const BACKGROUND = readFileSync(join(ROOT, "extension/background.js"), "utf8");
const TOOLS2_GO = readFileSync(join(ROOT, "internal/mcpserver/tools2.go"), "utf8");

test("allowlisted tab-scoped CDP methods are accepted", () => {
  const expected = [
    "CSS.enable",
    "CSS.getMatchedStylesForNode",
    "DOM.getBoxModel",
    "DOM.getDocument",
    "DOM.pushNodesByBackendIdsToFrontend",
    "DOM.resolveNode",
    "Emulation.clearDeviceMetricsOverride",
    "Emulation.setCPUThrottlingRate",
    "Emulation.setDeviceMetricsOverride",
    "Emulation.setEmulatedMedia",
    "Emulation.setGeolocationOverride",
    "Emulation.setUserAgentOverride",
    "Input.dispatchKeyEvent",
    "Input.dispatchMouseEvent",
    "Input.insertText",
    "Network.emulateNetworkConditions",
    "Network.setExtraHTTPHeaders",
    "Page.bringToFront",
    "Page.captureScreenshot",
    "Page.reload",
    "Runtime.callFunctionOn",
  ];
  expect([...ALLOWED_CDP_METHODS].sort()).toEqual(expected.sort());
  for (const m of expected) {
    expect(isAllowedCdpMethod(m)).toBe(true);
    expect(cdpMethodRefusal(m)).toBe(null);
  }
});

test("blocked CDP methods are refused with an explicit error naming the method", () => {
  const blocked = [
    "Storage.getCookies",
    "Storage.clearCookies",
    "Storage.setCookies",
    "Network.getAllCookies",
    "Network.clearBrowserCookies",
    "Network.getCookies",
    "Network.setCookie",
    "DOM.setFileInputFiles",
    "Browser.getVersion",
    "Browser.close",
    "Target.createTarget",
    "Target.getTargets",
    "Fetch.enable",
    "Fetch.continueRequest",
    "Page.reload ",
    " Page.reload",
    "page.reload",
    "",
  ];
  for (const m of blocked) {
    expect(isAllowedCdpMethod(m)).toBe(false);
    const why = cdpMethodRefusal(m);
    expect(why).not.toBe(null);
    expect(why).toContain(m);
  }
  expect(isAllowedCdpMethod(null)).toBe(false);
  expect(cdpMethodRefusal(undefined)).not.toBe(null);
});

test("allowlist contains no forbidden domains or dangerous methods", () => {
  for (const m of ALLOWED_CDP_METHODS) {
    expect(m.startsWith("Storage.")).toBe(false);
    expect(m.startsWith("Browser.")).toBe(false);
    expect(m.startsWith("Target.")).toBe(false);
    expect(m.startsWith("Fetch.")).toBe(false);
    expect(m).not.toBe("Network.getAllCookies");
    expect(m).not.toBe("Network.clearBrowserCookies");
    expect(m).not.toBe("DOM.setFileInputFiles");
  }
});

test("extension and MCP server CDP allowlists stay in lockstep", () => {
  const blockMatch = TOOLS2_GO.match(/var allowedCDPMethods = map\[string\]bool\{([\s\S]*?)\}/);
  expect(blockMatch).not.toBe(null);
  const goMethods = [...blockMatch![1].matchAll(/"([^"]+)"\s*:\s*true/g)].map((m) => m[1]).sort();
  expect(goMethods).toEqual([...ALLOWED_CDP_METHODS].sort());
});

test("cookieTabRefusal allows only http and https pages", () => {
  for (const ok of [
    "https://example.com/",
    "http://localhost:3000/login",
    "https://app.example.co.uk/path?q=1",
    "http://127.0.0.1:8080/",
  ]) {
    expect(cookieTabRefusal(ok)).toBe(null);
  }
  for (const bad of [
    "chrome://extensions/",
    "chrome-extension://abcdef/shell.html",
    "file:///etc/passwd",
    "about:blank",
    "javascript:alert(1)",
    "not a url",
    "",
    null,
    undefined,
  ]) {
    expect(cookieTabRefusal(bad)).not.toBe(null);
  }
});

test("cookieDomainRefusal allows same host and registrable parent domain, rejects unrelated domains", () => {
  // Exact matches and leading-dot same-host
  expect(cookieDomainRefusal("https://app.example.com/dash", "app.example.com")).toBe(null);
  expect(cookieDomainRefusal("https://app.example.com/dash", ".app.example.com")).toBe(null);
  expect(cookieDomainRefusal("https://app.example.com/dash", "APP.EXAMPLE.COM")).toBe(null);
  expect(cookieDomainRefusal("http://localhost:3000/", "localhost")).toBe(null);
  expect(cookieDomainRefusal("http://127.0.0.1:8080/", "127.0.0.1")).toBe(null);

  // Parent domain matches
  expect(cookieDomainRefusal("https://app.example.com/dash", "example.com")).toBe(null);
  expect(cookieDomainRefusal("https://app.example.com/dash", ".example.com")).toBe(null);
  expect(cookieDomainRefusal("https://a.b.example.com/", "b.example.com")).toBe(null);

  // Unrelated domains, suffix tricks, subdomains, bare TLDs, IP tricks, malformed
  const rejected = [
    ["https://app.example.com/", "evil.com"],
    ["https://app.example.com/", "other.example.com"],
    ["https://example.com/", "sub.example.com"],
    ["https://notexample.com/", "example.com"],
    ["https://app.example.com/", "com"],
    ["https://app.example.com/", ".com"],
    ["https://app.example.com/", "..example.com"],
    ["https://app.example.com/", "example.com."],
    ["https://app.example.com/", "example.com/path"],
    ["https://app.example.com/", "example.com:443"],
    ["https://app.example.com/", " example.com"],
    ["https://app.example.com/", ""],
    ["http://127.0.0.1:8080/", "0.0.1"],
    ["chrome://settings/", "settings"],
  ] as const;
  for (const [tabUrl, domain] of rejected) {
    expect(cookieDomainRefusal(tabUrl, domain)).not.toBe(null);
  }
});

test("cookieValuesForExport omits httpOnly cookies even when values are requested", () => {
  const cookies = [
    { name: "session_id", value: "secret-httponly", httpOnly: true },
    { name: "theme", value: "dark", httpOnly: false },
    { name: "lang", value: "en" },
  ];
  expect(cookieValuesForExport(cookies)).toEqual([
    { name: "theme", value: "dark" },
    { name: "lang", value: "en" },
  ]);
  expect(cookieValuesForExport(null)).toEqual([]);
});

test("wiring: background.js enforces cdp allowlist, scopes cookies, adds upload_file, and bumps BUILD", () => {
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-06-create-tab-agnostic'");
  expect(BACKGROUND).toContain("from './cdp-guard.js'");

  // case 'cdp' must guard before sendTo()
  const cdpCase = BACKGROUND.match(/case 'cdp':\s*\{([\s\S]*?)\n\s*\}/);
  expect(cdpCase).not.toBe(null);
  expect(cdpCase![1]).toContain("cdpMethodRefusal(cmd.method)");
  expect(cdpCase![1].indexOf("cdpMethodRefusal")).toBeLessThan(cdpCase![1].indexOf("sendTo("));

  // case 'upload_file' exists and calls DOM.setFileInputFiles internally
  const uploadCase = BACKGROUND.match(/case 'upload_file':\s*\{([\s\S]*?)\n    \}/);
  expect(uploadCase).not.toBe(null);
  expect(uploadCase![1]).toContain("DOM.setFileInputFiles");

  // case 'cookies' uses attached tab URL, Network.getCookies, Network.deleteCookies, and guards
  const cookiesCase = BACKGROUND.match(/case 'cookies':\s*\{([\s\S]*?)\n\s*throw new Error\('cookies action must be get, set or clear'\);\n\s*\}/);
  expect(cookiesCase).not.toBe(null);
  const body = cookiesCase![1];
  expect(body).toContain("chrome.tabs.get(currentTab())");
  expect(body).toContain("cookieTabRefusal(");
  expect(body).toContain("cookieDomainRefusal(");
  expect(body).toContain("cookieValuesForExport(");
  expect(body).toContain("Network.getCookies");
  expect(body).toContain("Network.deleteCookies");
  expect(body).not.toContain("Storage.getCookies");
  expect(body).not.toContain("Network.clearBrowserCookies");
});
