// Negative control for extension/dom-act-guard.js (1 Dec 2026, widened 4 Dec 2026).
// Run with: bun test tests/dom_act_guard.test.ts
//
// The dom_* acts work through chrome.scripting, so a foreign extension frame cannot stop them
// (it does stop chrome.debugger: WhatsApp Web, 27 Nov). Until 4 Dec they ran on app.devin.ai
// only. Jay asked for them everywhere (4 Dec). Two things still stop them:
//   1. the tab: an act runs only on a tab we opened; an unowned tab is refused (force:true alone is not sufficient);
//   2. a real send: a click on a Send control, or Enter in a message box, needs confirm:true,
//      and no act is ever a step inside a batch, so that confirm cannot be buried.
import { expect, test } from "bun:test";
import {
  domActRefusal, isDomActSite, DOM_ACT_TOOLS, DOM_ACT_ORIGINS, domActBatchRefusal,
  isActablePage, SEND_LABEL, SEND_ICON,
} from "../extension/dom-act-guard.js";

test("no standing origin bypasses ownership without a tab lease", () => {
  expect(DOM_ACT_ORIGINS).toEqual([]);
  expect(isDomActSite("https://app.devin.ai/org/example/settings")).toBe(false);
  expect(isDomActSite("https://app.devin.ai.evil.test/settings")).toBe(false);
  expect(isDomActSite("http://app.devin.ai/settings")).toBe(false);
  expect(isDomActSite("https://evil.test/?u=https://app.devin.ai/")).toBe(false);
});

test("an act runs on any web page when the tab is ours", () => {
  expect(domActRefusal("dom_click", "https://web.whatsapp.com/", { ours: true })).toBe(null);
  expect(domActRefusal("dom_key", "https://mail.google.com/", { ours: true })).toBe(null);
  expect(domActRefusal("dom_fill", "http://localhost:3000/", { ours: true })).toBe(null);
});

test("unowned tabs require an explicit user-granted tab lease; force:true and standing origins do not bypass", () => {
  const unowned = domActRefusal("dom_click", "https://web.whatsapp.com/", {});
  expect(unowned).toContain("Nothing was clicked or typed");
  expect(unowned).toContain("not owned");
  expect(unowned).toContain("tab lease");

  const forced = domActRefusal("dom_click", "https://web.whatsapp.com/", { force: true });
  expect(forced).toContain("Nothing was clicked or typed");
  expect(forced).toContain("force:true alone is not sufficient");

  const devinUnowned = domActRefusal("dom_click", "https://app.devin.ai/settings", {});
  expect(devinUnowned).toContain("not owned");
  expect(devinUnowned).toContain("tab lease");

  const devinForced = domActRefusal("dom_click", "https://app.devin.ai/settings", { force: true });
  expect(devinForced).toContain("not owned");
  expect(devinForced).toContain("tab lease");

  expect(domActRefusal("dom_click", "https://web.whatsapp.com/", { leased: true })).toBe(null);
  expect(domActRefusal("dom_click", "https://app.devin.ai/settings", { leased: true })).toBe(null);
});

test("never a privileged or non-web page, even owned, forced, or leased", () => {
  for (const u of ["chrome://extensions/", "chrome-extension://abc/x.html", "file:///etc/hosts", "about:blank", "", undefined]) {
    expect(isActablePage(u)).toBe(false);
    expect(domActRefusal("dom_click", u, { force: true, ours: true, leased: true })).not.toBe(null);
  }
});

test("send words: a label that starts with one, never one that only contains it", () => {
  for (const w of ["Send", "send message", "  Send ", "Post", "Reply", "Reply all", "Submit", "Comment", "Publish", "Senden", "Enviar"]) {
    expect(SEND_LABEL.test(w)).toBe(true);
  }
  for (const w of ["Sender details", "Posts", "Comments", "Export chat", "Without media", "More", "Menu", "Resend code later", ""]) {
    expect(SEND_LABEL.test(w)).toBe(false);
  }
  for (const i of ["send", "wds-ic-send-filled", "send-button"]) expect(SEND_ICON.test(i)).toBe(true);
  for (const i of ["menu", "sender", "resend", ""]) expect(SEND_ICON.test(i)).toBe(false);
});

test("no act is ever a step in a batch, including nested batches", () => {
  expect(domActBatchRefusal([{ type: "dom_read" }, { type: "dom_scroll" }])).toBe(null);
  expect(domActBatchRefusal([{ type: "dom_read" }, { type: "dom_collect" }])).toContain("step 1");
  expect(domActBatchRefusal([{ type: "dom_read" }, { type: "dom_click", text: "Send" }])).toContain("step 1");
  expect(domActBatchRefusal([{ type: "dom_fill", value: "x" }])).toContain("step 0");
  expect(domActBatchRefusal([{ type: "dom_key", key: "Enter" }])).toContain("step 0");
  expect(domActBatchRefusal([{ type: "batch", cmds: [{ type: "dom_click", text: "Send" }] }])).toContain("step 0");
});

test("the act tools are dom_click, dom_fill and dom_key", () => {
  expect([...DOM_ACT_TOOLS].sort()).toEqual(["dom_click", "dom_fill", "dom_key"]);
});
