// Negative control for extension/dom-act-guard.js (1 Dec 2026, widened 4 Dec 2026).
// Run with: bun test tests/dom_act_guard.test.ts
//
// The dom_* acts work through chrome.scripting, so a foreign extension frame cannot stop them
// (it does stop chrome.debugger: WhatsApp Web, 27 Nov). Until 4 Dec they ran on app.devin.ai
// only. Jay asked for them everywhere (4 Dec). Two things still stop them:
//   1. the tab: an act runs only on a tab we opened, or one the owner named (force:true);
//   2. a real send: a click on a Send control, or Enter in a message box, needs confirm:true,
//      and no act is ever a step inside a batch, so that confirm cannot be buried.
import { expect, test } from "bun:test";
import {
  domActRefusal, isDomActSite, DOM_ACT_TOOLS, DOM_ACT_ORIGINS, domActBatchRefusal,
  isSendControl, keySends, sendRefusal, isActablePage,
} from "../extension/dom-act-guard.js";

test("app.devin.ai over https stays a standing named site", () => {
  expect(isDomActSite("https://app.devin.ai/org/example/settings")).toBe(true);
  expect(isDomActSite("https://app.devin.ai.evil.test/settings")).toBe(false);
  expect(isDomActSite("http://app.devin.ai/settings")).toBe(false);
  expect(isDomActSite("https://evil.test/?u=https://app.devin.ai/")).toBe(false);
  expect(DOM_ACT_ORIGINS).toEqual(["https://app.devin.ai"]);
});

test("an act runs on any web page when the tab is ours", () => {
  expect(domActRefusal("dom_click", "https://web.whatsapp.com/", { ours: true })).toBe(null);
  expect(domActRefusal("dom_key", "https://mail.google.com/", { ours: true })).toBe(null);
  expect(domActRefusal("dom_fill", "http://localhost:3000/", { ours: true })).toBe(null);
});

test("an act runs on the owner's tab only when he named it (force)", () => {
  const why = domActRefusal("dom_click", "https://web.whatsapp.com/", {});
  expect(why).toContain("Nothing was clicked or typed");
  expect(why).toContain("force:true");
  expect(domActRefusal("dom_click", "https://web.whatsapp.com/", { force: true })).toBe(null);
  // the standing site needs no force, as before
  expect(domActRefusal("dom_click", "https://app.devin.ai/settings", {})).toBe(null);
});

test("never a privileged or non-web page, even forced", () => {
  for (const u of ["chrome://extensions/", "chrome-extension://abc/x.html", "file:///etc/hosts", "about:blank", "", undefined]) {
    expect(isActablePage(u)).toBe(false);
    expect(domActRefusal("dom_click", u, { force: true, ours: true })).not.toBe(null);
  }
});

test("a Send control is recognised by its label or icon", () => {
  expect(isSendControl("Send", null)).toBe(true);
  expect(isSendControl("send message", null)).toBe(true);
  expect(isSendControl("  Send ", null)).toBe(true);
  expect(isSendControl("", "send")).toBe(true);
  expect(isSendControl("", "wds-ic-send-filled")).toBe(true);
  expect(isSendControl("Export chat", null)).toBe(false);
  expect(isSendControl("Without media", null)).toBe(false);
  expect(isSendControl("Sender details", null)).toBe(false);
  expect(isSendControl("Menu", "menu")).toBe(false);
});

test("Enter in a message box sends; Enter in a search input does not", () => {
  expect(keySends("Enter", 0, { editable: true })).toBe(true);
  expect(keySends("Enter", 0, { textarea: true })).toBe(true);
  expect(keySends("Enter", 4, { editable: true })).toBe(true);  // Cmd+Enter submits too
  expect(keySends("Enter", 8, { editable: true })).toBe(false); // Shift+Enter is a new line
  expect(keySends("Enter", 0, { input: true })).toBe(false);
  expect(keySends("Escape", 0, { editable: true })).toBe(false);
  expect(keySends("Enter", 0, {})).toBe(false);
});

test("a send needs confirm:true, and says nothing was sent", () => {
  expect(sendRefusal(true, false)).toContain("Nothing was sent");
  expect(sendRefusal(true, true)).toBe(null);
  expect(sendRefusal(false, false)).toBe(null);
});

test("no act is ever a step in a batch", () => {
  expect(domActBatchRefusal([{ type: "dom_read" }, { type: "dom_scroll" }, { type: "dom_collect" }])).toBe(null);
  expect(domActBatchRefusal([{ type: "dom_read" }, { type: "dom_click", text: "Send" }])).toContain("step 1");
  expect(domActBatchRefusal([{ type: "dom_fill", value: "x" }])).toContain("step 0");
  expect(domActBatchRefusal([{ type: "dom_key", key: "Enter" }])).toContain("step 0");
});

test("the act tools are dom_click, dom_fill and dom_key", () => {
  expect([...DOM_ACT_TOOLS].sort()).toEqual(["dom_click", "dom_fill", "dom_key"]);
});
