// Tab ownership enforcement in attach() and dom_read, plus password/credential redaction
// in dom_read controls mode.
//
// Run with: bun test tests/tab_ownership_guard.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  attachRefusal,
  domReadRefusal,
  isSensitiveInput,
  redactControlValue,
  SENSITIVE_AUTOCOMPLETE_TOKENS,
} from "../extension/tab-ownership-guard.js";

const HERE = import.meta.dir;
const BACKGROUND = readFileSync(join(HERE, "..", "extension", "background.js"), "utf8");

function caseBlock(name: string): string {
  const start = BACKGROUND.indexOf("case '" + name + "'");
  expect(start).toBeGreaterThan(-1);
  const next = BACKGROUND.indexOf("case '", start + 1);
  return BACKGROUND.slice(start, next === -1 ? BACKGROUND.length : next);
}

// ---- attachRefusal ----

test("attachRefusal allows owned tabs without force", () => {
  expect(attachRefusal(42, { ours: true })).toBeNull();
  expect(attachRefusal(42, { ours: true, force: false })).toBeNull();
});

test("attachRefusal refuses unowned tabs unless force is strictly true", () => {
  const why = attachRefusal(99, { ours: false, label: "Bank Account" });
  expect(why).toContain("refusing to drive a tab we did not open");
  expect(why).toContain("Bank Account");
  expect(why).toContain("force:true");

  // Falls back to tabId when no label is available.
  expect(attachRefusal(99, { ours: false })).toContain("99");

  // Strict boolean check: truthy non-booleans do not bypass the guard.
  expect(attachRefusal(99, { ours: false, force: "true" as unknown as boolean })).not.toBeNull();
  expect(attachRefusal(99, { ours: false, force: 1 as unknown as boolean })).not.toBeNull();

  // Explicit force:true allows attaching.
  expect(attachRefusal(99, { ours: false, force: true })).toBeNull();
});

// ---- domReadRefusal ----

test("domReadRefusal allows owned tabs and forced tabs on web pages", () => {
  expect(domReadRefusal("https://example.com/", { ours: true })).toBeNull();
  expect(domReadRefusal("http://localhost:3000/login", { ours: true })).toBeNull();
  expect(domReadRefusal("https://example.com/", { ours: false, force: true })).toBeNull();
});

test("domReadRefusal refuses unowned web tabs without force:true", () => {
  const why = domReadRefusal("https://mail.google.com/", { ours: false, tabId: 7 });
  expect(why).toContain("force:true");
  expect(why).toContain("https://mail.google.com/");

  // Standing dom_click site is NOT exempt for dom_read without ours or force:true.
  expect(domReadRefusal("https://app.devin.ai/settings", { ours: false })).not.toBeNull();

  // Truthy non-booleans do not bypass the guard.
  expect(domReadRefusal("https://example.com/", { ours: false, force: "true" as unknown as boolean })).not.toBeNull();
});

test("domReadRefusal refuses privileged and non-web pages even when owned or forced", () => {
  for (const url of [
    "chrome://extensions/",
    "chrome-extension://abcdefghijklmnop/options.html",
    "file:///etc/hosts",
    "about:blank",
    "",
    undefined,
  ]) {
    const why = domReadRefusal(url, { ours: true, force: true, tabId: 12 });
    expect(why).not.toBeNull();
    expect(why).toContain("web pages only");
  }
});

// ---- sensitive input detection & redaction ----

test("isSensitiveInput flags password inputs and sensitive autocomplete tokens", () => {
  expect(isSensitiveInput({ type: "password" })).toBe(true);
  expect(isSensitiveInput({ type: "PASSWORD" })).toBe(true);
  expect(isSensitiveInput({ type: "  password  " })).toBe(true);

  for (const token of ["current-password", "new-password", "one-time-code", "cc-number", "cc-csc"]) {
    expect(SENSITIVE_AUTOCOMPLETE_TOKENS).toContain(token);
    expect(isSensitiveInput({ type: "text", autocomplete: token })).toBe(true);
    expect(isSensitiveInput({ type: "text", autocomplete: `section-login ${token.toUpperCase()}` })).toBe(true);
  }

  expect(isSensitiveInput({ type: "text", autocomplete: "username" })).toBe(false);
  expect(isSensitiveInput({ type: "email", autocomplete: "email" })).toBe(false);
  expect(isSensitiveInput({ type: "search", autocomplete: "off" })).toBe(false);
  expect(isSensitiveInput({})).toBe(false);
});

test("redactControlValue omits plaintext for sensitive inputs and preserves normal inputs", () => {
  expect(redactControlValue({ type: "password" }, "secret")).toEqual({
    value: null,
    redacted: true,
    valueLength: 6,
  });
  expect(redactControlValue({ type: "password" }, "")).toEqual({
    value: null,
    redacted: true,
    valueLength: 0,
  });
  expect(redactControlValue({ type: "text", autocomplete: "one-time-code" }, "482910")).toEqual({
    value: null,
    redacted: true,
    valueLength: 6,
  });

  const normal = redactControlValue({ type: "text", autocomplete: "username" }, "alice@example.com");
  expect(normal).toEqual({ value: "alice@example.com" });
  expect("redacted" in normal).toBe(false);

  const longText = "a".repeat(80);
  expect(redactControlValue({ type: "text" }, longText)).toEqual({ value: "a".repeat(60) });
});

// ---- behavioral test of the injected dom_read controls function ----

test("dom_read controls mode redacts password and sensitive autocomplete inputs in-page", async () => {
  const block = caseBlock("dom_read");
  const m = block.match(/func:\s*(async\s*\([\s\S]*?\)\s*=>\s*\{[\s\S]*?\n        \}),/);
  expect(m).not.toBeNull();

  const makeInput = (attrs: Record<string, string>, value: string, rowText: string) => ({
    tagName: "INPUT",
    id: attrs.id || "",
    type: attrs.type || "text",
    value,
    innerText: "",
    checked: undefined,
    parentElement: { innerText: rowText, parentElement: null },
    getBoundingClientRect: () => ({ width: 120, height: 24 }),
    getAttribute: (name: string) => (name in attrs ? attrs[name] : null),
  });

  const elements = [
    makeInput({ id: "pw", name: "password", type: "password" }, "secret", "Password field"),
    makeInput({ id: "otp", name: "code", type: "text", autocomplete: "one-time-code" }, "998877", "Verification code"),
    makeInput({ id: "card", name: "cvv", type: "text", autocomplete: "billing cc-csc" }, "123", "Security code"),
    makeInput({ id: "user", name: "username", type: "text", autocomplete: "username" }, "alice", "Username field"),
  ];

  const fakeDocument = {
    querySelectorAll: () => elements,
    querySelector: () => null,
    body: { innerText: "" },
  };

  const fn = new Function("document", "getComputedStyle", `return (${m![1]});`)(
    fakeDocument,
    () => ({ overflowY: "visible" })
  );

  const controls = await fn("controls", null, 8000, false, 0, SENSITIVE_AUTOCOMPLETE_TOKENS);
  expect(controls).toHaveLength(4);

  // Password input: value is null, redacted is true, valueLength is 6, and "secret" never appears.
  expect(controls[0]).toMatchObject({
    id: "pw",
    value: null,
    redacted: true,
    valueLength: 6,
  });
  expect(JSON.stringify(controls)).not.toContain("secret");

  // Sensitive autocomplete inputs are also redacted.
  expect(controls[1]).toMatchObject({ id: "otp", value: null, redacted: true, valueLength: 6 });
  expect(controls[2]).toMatchObject({ id: "card", value: null, redacted: true, valueLength: 3 });
  expect(JSON.stringify(controls)).not.toContain("998877");
  expect(JSON.stringify(controls)).not.toContain('"123"');

  // Non-sensitive input keeps its plaintext value.
  expect(controls[3]).toMatchObject({ id: "user", value: "alice" });
  expect(controls[3].redacted).toBeUndefined();
});

// ---- source-wiring assertions on extension/background.js ----

test("wiring: background.js imports tab-ownership-guard and bumps BUILD", () => {
  expect(BACKGROUND).toContain("from './tab-ownership-guard.js'");
  expect(BACKGROUND).toContain("attachRefusal");
  expect(BACKGROUND).toContain("domReadRefusal");
  expect(BACKGROUND).toContain("SENSITIVE_AUTOCOMPLETE_TOKENS");
  // Adapted to e77 lineage: BUILD must move off the e77 base and keep the tab-ownership stamp.
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-06-create-tab-agnostic'");
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-15-window-lease-v1'");
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-15-cookie-scope-cdp-allowlist'");
  expect(BACKGROUND).toContain("const BUILD = '2026-12-15-tab-ownership-redaction'");
});

test("wiring: attach() enforces ownership before chrome.debugger.attach", () => {
  const attachStart = BACKGROUND.indexOf("async function attach(");
  expect(attachStart).toBeGreaterThan(-1);
  const attachEnd = BACKGROUND.indexOf("async function detachTab(", attachStart);
  const attachFn = BACKGROUND.slice(attachStart, attachEnd);

  expect(attachFn).toContain("async function attach(tabId, requiredOwner = null, opts = {})");
  const guardIdx = attachFn.indexOf("attachRefusal(");
  const debuggerIdx = attachFn.indexOf("chrome.debugger.attach(");
  expect(guardIdx).toBeGreaterThan(-1);
  expect(debuggerIdx).toBeGreaterThan(-1);
  expect(guardIdx).toBeLessThan(debuggerIdx);

  // Guard must run before the already-attached early return, or a foreign tab
  // attached once with force:true would be re-driven by later unforced calls.
  const earlyIdx = attachFn.indexOf("if (attached.has(tabId))");
  expect(earlyIdx).toBeGreaterThan(-1);
  expect(guardIdx).toBeLessThan(earlyIdx);
});

test("wiring: run() auto-attach uses default force:false while case 'attach' forwards cmd.force === true", () => {
  const runStart = BACKGROUND.indexOf("async function run(cmd)");
  const switchStart = BACKGROUND.indexOf("switch (cmd.type)", runStart);
  const runPreamble = BACKGROUND.slice(runStart, switchStart);

  // Auto-attach must NOT pass force: true.
  expect(runPreamble).toContain("await attach(cmd.tabId, verifyOwner ? cmd.agent : null, { allowFile: cmd.allowFile === true });");
  expect(runPreamble).not.toContain("force");

  // Explicit case 'attach' forwards { force: !verifyOwner && cmd.force === true, allowFile }.
  const attachCase = caseBlock("attach");
  expect(attachCase).toContain("await attach(tabId, verifyOwner ? cmd.agent : null, { force: !verifyOwner && cmd.force === true, allowFile })");
});

test("wiring: case 'dom_read' enforces domReadRefusal before chrome.scripting.executeScript", () => {
  const domReadCase = caseBlock("dom_read");
  const guardIdx = domReadCase.indexOf("domReadRefusal(");
  const execIdx = domReadCase.indexOf("chrome.scripting.executeScript(");
  expect(guardIdx).toBeGreaterThan(-1);
  expect(execIdx).toBeGreaterThan(-1);
  expect(guardIdx).toBeLessThan(execIdx);
  expect(domReadCase).toContain("SENSITIVE_AUTOCOMPLETE_TOKENS");
  expect(domReadCase).toContain("redacted: true");
  expect(domReadCase).toContain("valueLength");
});
