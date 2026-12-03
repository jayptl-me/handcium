// Negative control for the WhatsApp rules in extension/whatsapp-guard.js (28 Nov 2026).
// Run with: bun test tests/whatsapp_guard.test.mjs
//
// Two holes this pins shut: a send or type that lands on a page that is not WhatsApp (the
// send button selector matches any page with a "Send" button), and a batch that carries a
// send, which no human ever confirmed.
import { expect, test } from "bun:test";
import { batchRefusal, isWhatsAppUrl, needsWhatsAppPage } from "../extension/whatsapp-guard.js";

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

test("a batch may compose but never send", () => {
  expect(batchRefusal([{ type: "dom_type", text: "hi" }])).toBe(null);
  expect(batchRefusal([{ type: "dom_type" }, { type: "press", key: "Tab" }])).toBe(null);
  const one = batchRefusal([{ type: "dom_send", confirm: true }]);
  expect(typeof one).toBe("string");
  expect(one).toContain("dom_send");
  const later = batchRefusal([{ type: "dom_type" }, { type: "dom_send" }]);
  expect(typeof later).toBe("string");
  expect(later).toContain("step 1");
  expect(batchRefusal([])).toBe(null);
  expect(batchRefusal(undefined)).toBe(null);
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
  // Ordinary steps still run, and the match is exact: the extension's switch is exact too.
  expect(batchRefusal([{ type: "click" }, { type: "eval" }])).toBe(null);
  expect(batchRefusal([{ type: "Reload_Extension" }])).toBe(null);
});
