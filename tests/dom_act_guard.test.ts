// Negative control for extension/dom-act-guard.js (1 Dec 2026).
// Run with: bun test tests/dom_act_guard.test.ts
//
// dom_click and dom_fill act without the debugger, so a foreign extension frame cannot
// stop them. That also means nothing but this allow-list stops them landing on the
// wrong site. Only pages the owner named for this job are allowed.
import { expect, test } from "bun:test";
import { domActRefusal, isDomActSite, DOM_ACT_TOOLS, DOM_ACT_ORIGINS, domActBatchRefusal } from "../extension/dom-act-guard.js";

test("only app.devin.ai over https is an allowed site", () => {
  expect(isDomActSite("https://app.devin.ai/org/jayptl-me/settings")).toBe(true);
  expect(isDomActSite("https://app.devin.ai/")).toBe(true);
  expect(isDomActSite("https://app.devin.ai.evil.test/settings")).toBe(false);
  expect(isDomActSite("http://app.devin.ai/settings")).toBe(false);
  expect(isDomActSite("https://web.whatsapp.com/")).toBe(false);
  expect(isDomActSite("https://mail.google.com/")).toBe(false);
  expect(isDomActSite(undefined)).toBe(false);
  expect(isDomActSite("")).toBe(false);
  expect(isDomActSite("https://appxdevin.ai/settings")).toBe(false);
  expect(isDomActSite("https://app-devin.ai/settings")).toBe(false);
  expect(isDomActSite("https://evil.test/?u=https://app.devin.ai/")).toBe(false);
});

test("the in-page origin list matches the site list", () => {
  expect(DOM_ACT_ORIGINS).toEqual(["https://app.devin.ai"]);
});

test("a batch may not carry a dom_click or dom_fill", () => {
  expect(domActBatchRefusal([{ type: "dom_read" }])).toBe(null);
  expect(domActBatchRefusal([{ type: "dom_read" }, { type: "dom_click", text: "Send" }])).toContain("step 1");
  expect(domActBatchRefusal([{ type: "dom_fill", value: "x" }])).toContain("step 0");
});

test("the act tools are dom_click and dom_fill", () => {
  expect([...DOM_ACT_TOOLS].sort()).toEqual(["dom_click", "dom_fill"]);
});

test("a refusal names the page and says nothing happened", () => {
  const why = domActRefusal("dom_click", "https://mail.google.com/");
  expect(why).toContain("app.devin.ai");
  expect(why).toContain("Nothing was clicked or typed");
  expect(domActRefusal("dom_click", "https://app.devin.ai/settings")).toBe(null);
});
