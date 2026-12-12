// Negative control for the WhatsApp rules in extension/whatsapp-guard.js (28 Nov 2026).
// Run with: bun test tests/whatsapp_guard.test.mjs
//
// Two holes this pins shut: a send or type that lands on a page that is not WhatsApp (the
// send button selector matches any page with a "Send" button), and a batch that carries a
// send, which no human ever confirmed.
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  batchRefusal, isWhatsAppUrl, needsWhatsAppPage,
  whatsAppTabRefusal, whatsAppTypeRefusal,
} from "../extension/whatsapp-guard.js";

const BACKGROUND = readFileSync(join(import.meta.dir, "..", "extension", "background.js"), "utf8");

function caseBlock(name: string): string {
  const start = BACKGROUND.indexOf("case '" + name + "'");
  expect(start).toBeGreaterThan(-1);
  const next = BACKGROUND.indexOf("case '", start + 1);
  return BACKGROUND.slice(start, next === -1 ? BACKGROUND.length : next);
}

test("only web.whatsapp.com counts as the WhatsApp page", () => {
  expect(isWhatsAppUrl("https://web.whatsapp.com/")).toBe(true);
  expect(isWhatsAppUrl("https://web.whatsapp.com/send?phone=1")).toBe(true);
  expect(isWhatsAppUrl("https://mail.google.com/mail/u/0/#drafts")).toBe(false);
  expect(isWhatsAppUrl("https://web.whatsapp.com.evil.test/")).toBe(false);
  expect(isWhatsAppUrl("http://web.whatsapp.com/")).toBe(false);
  expect(isWhatsAppUrl(undefined)).toBe(false);
  expect(isWhatsAppUrl("")).toBe(false);
});

test("the four WhatsApp DOM tools demand that page, and nothing else does", () => {
  for (const t of ["dom_search", "dom_type", "dom_send", "dom_open_chat"]) {
    expect(needsWhatsAppPage(t)).toBe(true);
  }
  for (const t of ["eval", "click", "snapshot", "dom_read", "batch"]) {
    expect(needsWhatsAppPage(t)).toBe(false);
  }
});

test("WhatsApp handlers require tab ownership and https://web.whatsapp.com/", () => {
  expect(whatsAppTabRefusal("dom_send", "https://web.whatsapp.com/", { ours: true })).toBe(null);
  expect(whatsAppTabRefusal("dom_open_chat", "https://web.whatsapp.com/", { ours: false })).toContain("not owned");
  expect(whatsAppTabRefusal("dom_type", "https://mail.google.com/", { ours: true })).toContain("web.whatsapp.com");
  expect(whatsAppTabRefusal("dom_search", "https://web.whatsapp.com/", {})).toContain("not owned");
});

test("dom_type rejects newlines unless confirm:true", () => {
  expect(whatsAppTypeRefusal("hello there")).toBe(null);
  expect(whatsAppTypeRefusal("line1\nline2")).toContain("confirm:true");
  expect(whatsAppTypeRefusal("line1\r\nline2")).toContain("confirm:true");
  expect(whatsAppTypeRefusal("line1\rline2")).toContain("confirm:true");
  expect(whatsAppTypeRefusal("line1\nline2", { confirm: false })).toContain("confirm:true");
  expect(whatsAppTypeRefusal("line1\nline2", { confirm: true })).toBe(null);
});

test("a batch blocks dom_send, dom_type, and CDP input commands at top level and nested", () => {
  expect(batchRefusal([{ type: "dom_read" }, { type: "status" }])).toBe(null);
  expect(batchRefusal([])).toBe(null);
  expect(batchRefusal(undefined)).toBe(null);

  for (const blocked of ["dom_send", "dom_type", "act", "click", "fill", "type", "press"]) {
    const top = batchRefusal([{ type: blocked, confirm: true }]);
    expect(typeof top).toBe("string");
    expect(top).toContain(blocked);

    const later = batchRefusal([{ type: "status" }, { type: blocked }]);
    expect(typeof later).toBe("string");
    expect(later).toContain("step 1");
    expect(later).toContain(blocked);

    const nested = batchRefusal([{ type: "batch", cmds: [{ type: "status" }, { type: blocked }] }]);
    expect(typeof nested).toBe("string");
    expect(nested).toContain("step 0");
    expect(nested).toContain(blocked);

    const deeplyNested = batchRefusal([
      { type: "batch", cmds: [{ type: "batch", cmds: [{ type: blocked }] }] },
    ]);
    expect(typeof deeplyNested).toBe("string");
    expect(deeplyNested).toContain(blocked);
  }
});

test("a batch may not carry a reload either - it tears the worker down mid-batch", () => {
  const one = batchRefusal([{ type: "reload_extension" }]);
  expect(typeof one).toBe("string");
  expect(one).toContain("reload_extension");
  expect(one).toContain("inflight 0");
  const later = batchRefusal([{ type: "status" }, { type: "reload_extension" }]);
  expect(typeof later).toBe("string");
  expect(later).toContain("step 1");
  // `batch` runs whatever steps it is given, including a nested batch.
  const nested = batchRefusal([{ type: "batch", cmds: [{ type: "reload_extension" }] }]);
  expect(typeof nested).toBe("string");
  expect(nested).toContain("reload_extension");
  // Ordinary read steps still run, and the match is exact: the extension's switch is exact too.
  expect(batchRefusal([{ type: "snapshot" }, { type: "eval" }])).toBe(null);
  expect(batchRefusal([{ type: "Reload_Extension" }])).toBe(null);
});

test("wiring: background.js WhatsApp handlers enforce ownership, in-page origin, and newline guard", () => {
  const reqIdx = BACKGROUND.indexOf("async function requireWhatsApp(");
  expect(reqIdx).toBeGreaterThan(-1);
  const reqFn = BACKGROUND.slice(reqIdx, BACKGROUND.indexOf("\n}\n", reqIdx) + 3);
  expect(reqFn).toContain("ownedTabs.has(tabId)");
  expect(reqFn).toContain("owners.get(tabId)");
  expect(reqFn).toContain("whatsAppTabRefusal(");

  for (const name of ["dom_search", "dom_type", "dom_send", "dom_open_chat"]) {
    const block = caseBlock(name);
    expect(block).toContain(`requireWhatsApp('${name}', tabId, cmd.agent)`);
    expect(block).toContain("location.origin !== 'https://web.whatsapp.com'");
  }
  expect(caseBlock("dom_type")).toContain("whatsAppTypeRefusal(");
});
