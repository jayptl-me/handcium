// The page half of the debugger-free acts, run as shipped (4 Dec 2026).
// Run with: bun test tests/dom_page.test.ts
//
// extension/dom-page.js is the one file the extension injects into a tab, so these tests load
// that exact file and call what it put on globalThis. Elements are small fakes with only what
// the decisions read (tag, attributes, closest, focus state): enough to bite the send rules and
// the row merge without a browser.
import { expect, test } from "bun:test";
import { SEND_LABEL, SEND_ICON } from "../extension/dom-act-guard.js";
import "../extension/dom-page.js";

const D = (globalThis as any).__diaDom;
const L = new RegExp(SEND_LABEL.source, "i");
const I = new RegExp(SEND_ICON.source, "i");

type Fake = {
  tagName: string; attrs: Record<string, string>; innerText?: string; type?: string;
  isContentEditable?: boolean; parent?: Fake; kids?: Fake[];
  getAttribute(n: string): string | null; closest(sel: string): Fake | null; querySelector(sel: string): Fake | null;
};

const CLICKABLE = (e: Fake) => ["BUTTON", "A"].includes(e.tagName) || e.attrs.role === "button" || e.attrs.role === "link" || e.attrs.role === "menuitem" || e.attrs.type === "submit";

function el(tagName: string, attrs: Record<string, string> = {}, extra: Partial<Fake> = {}, kids: Fake[] = []): Fake {
  const e: Fake = {
    tagName, attrs, kids, ...extra,
    getAttribute(n) { return n in this.attrs ? this.attrs[n] : null; },
    closest(_sel) { let c: Fake | undefined = this; while (c) { if (CLICKABLE(c)) return c; c = c.parent; } return null; },
    querySelector(_sel) {
      const walk = (x: Fake): Fake | null => { for (const k of x.kids || []) { if ("data-icon" in k.attrs) return k; const f = walk(k); if (f) return f; } return null; };
      return walk(this);
    },
  };
  for (const k of kids) k.parent = e;
  return e;
}

test("a Send button is a send, by label or by icon", () => {
  expect(D.isSend(el("BUTTON", { "aria-label": "Send" }), L, I)).toBe(true);
  expect(D.isSend(el("BUTTON", {}, {}, [el("SPAN", { "data-icon": "wds-ic-send-filled" })]), L, I)).toBe(true);
  expect(D.isSend(el("BUTTON", { "data-testid": "send-button" }), L, I)).toBe(true);
  expect(D.isSend(el("BUTTON", { title: "Send" }), L, I)).toBe(true);
});

test("the icon inside a Send button is a send too: its click bubbles to the button", () => {
  const svg = el("svg");
  el("BUTTON", { "aria-label": "Send" }, {}, [svg]);
  expect(D.isSend(svg, L, I)).toBe(true);
});

test("menu items on the way to an export are not sends", () => {
  for (const name of ["Menu", "More", "Export chat", "Without media", "Include media"]) {
    expect(D.isSend(el("DIV", { role: "button", "aria-label": name }, { innerText: name }), L, I)).toBe(false);
  }
});

test("Enter in a message box sends; in a search box it does not", () => {
  const composer = el("DIV", { contenteditable: "true" }, { isContentEditable: true });
  const search = el("INPUT", { "aria-label": "Search or start a new chat" }, { type: "text" });
  const chatInput = el("INPUT", { placeholder: "Type a message" }, { type: "text" });
  expect(D.keySends(composer, composer, "Enter", 0, L, I)).toBe(true);
  expect(D.keySends(el("TEXTAREA"), null, "Enter", 0, L, I)).toBe(true);
  expect(D.keySends(chatInput, chatInput, "Enter", 0, L, I)).toBe(true);
  expect(D.keySends(search, search, "Enter", 0, L, I)).toBe(false);
  expect(D.keySends(composer, composer, "Enter", 8, L, I)).toBe(false);   // Shift+Enter: a new line
  expect(D.keySends(composer, composer, "Escape", 0, L, I)).toBe(false);
});

test("the other ways to press Enter are still Enter", () => {
  const composer = el("DIV", {}, { isContentEditable: true });
  for (const k of ["\r", "\n", "Return", "NumpadEnter"]) {
    expect(D.keyName(k)).toBe("Enter");
    expect(D.keySends(composer, composer, k, 0, L, I)).toBe(true);
  }
  expect(D.keyName("F13")).toBe(null);
  expect(D.keyName("\u0001")).toBe(null);
});

test("Enter aimed at the page body still sends when the composer has focus", () => {
  const body = el("BODY");
  const composer = el("DIV", {}, { isContentEditable: true });
  expect(D.keySends(body, composer, "Enter", 0, L, I)).toBe(true);
});

test("Enter or Space on the Send button itself is a send", () => {
  const send = el("BUTTON", { "aria-label": "Send" });
  expect(D.keySends(send, send, "Enter", 0, L, I)).toBe(true);
  expect(D.keySends(send, send, " ", 0, L, I)).toBe(true);
  expect(D.keySends(el("BODY"), send, "Space", 0, L, I)).toBe(true);
});

const row = (k: string) => ({ k, text: k });
const keys = (out: { k: string }[]) => out.map((x) => x.k);

test("walking up, older rows go in front, in page order", () => {
  const out: any[] = [], known = new Set<string>();
  D.mergeRows(out, known, ["m5", "m6", "m7"].map(row));
  D.mergeRows(out, known, ["m2", "m3", "m4", "m5"].map(row));   // scrolled up, overlap at m5
  D.mergeRows(out, known, ["m1", "m2"].map(row));
  expect(keys(out)).toEqual(["m1", "m2", "m3", "m4", "m5", "m6", "m7"]);
});

test("a row that appears between known rows lands between them, not at the end", () => {
  const out: any[] = [], known = new Set<string>();
  D.mergeRows(out, known, ["a", "c", "d"].map(row));
  D.mergeRows(out, known, ["a", "b", "c"].map(row));   // b was not rendered the first time
  expect(keys(out)).toEqual(["a", "b", "c", "d"]);
});

test("a row seen twice is kept once, and a new latest row goes last", () => {
  const out: any[] = [], known = new Set<string>();
  expect(D.mergeRows(out, known, ["a", "b"].map(row))).toBe(2);
  expect(D.mergeRows(out, known, ["a", "b"].map(row))).toBe(0);
  D.mergeRows(out, known, ["b", "z"].map(row));
  expect(keys(out)).toEqual(["a", "b", "z"]);
});

test("clickElement dispatches the full pointer and mouse sequence at the element center", () => {
  const events: Array<{ ctor: string; type: string; init: any }> = [];
  const prevWindow = (globalThis as any).window;
  const prevPointer = (globalThis as any).PointerEvent;
  const prevMouse = (globalThis as any).MouseEvent;
  class FakePointerEvent {
    ctor = "PointerEvent";
    constructor(public type: string, public init: any) {}
  }
  class FakeMouseEvent {
    ctor = "MouseEvent";
    constructor(public type: string, public init: any) {}
  }
  (globalThis as any).window = {};
  (globalThis as any).PointerEvent = FakePointerEvent;
  (globalThis as any).MouseEvent = FakeMouseEvent;
  try {
    const rect = { left: 10, top: 20, width: 100, height: 40 };
    const fakeEl = {
      getBoundingClientRect: () => rect,
      dispatchEvent: (ev: any) => {
        events.push({ ctor: ev.ctor, type: ev.type, init: ev.init });
        return true;
      },
    };
    const out = D.clickElement(fakeEl);
    expect(out).toBe(rect);
    expect(events.map((e) => [e.ctor, e.type])).toEqual([
      ["PointerEvent", "pointerover"],
      ["PointerEvent", "pointerdown"],
      ["MouseEvent", "mousedown"],
      ["PointerEvent", "pointerup"],
      ["MouseEvent", "mouseup"],
      ["MouseEvent", "click"],
    ]);
    for (const e of events) {
      expect(e.init.bubbles).toBe(true);
      expect(e.init.cancelable).toBe(true);
      expect(e.init.clientX).toBe(60);
      expect(e.init.clientY).toBe(40);
    }
  } finally {
    (globalThis as any).window = prevWindow;
    (globalThis as any).PointerEvent = prevPointer;
    (globalThis as any).MouseEvent = prevMouse;
  }
});
