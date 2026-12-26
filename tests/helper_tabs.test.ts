// Background tabs in a person's window: what may be used, taken back and closed.
import { expect, test } from "bun:test";
import { abandonedTabs, hostWindow, originOf, provenRecords, SILENT_MS } from "../extension/helper-tabs.js";

const win = (id: number, more = {}) => ({ id, type: "normal", incognito: false, ...more });

test("the host is the oldest normal window that is not ours, or the one already in use", () => {
  const all = [win(9), win(4), win(2, { type: "popup" }), win(1, { incognito: true }), win(3)];
  expect(hostWindow(all, (id) => id === 3)).toBe(4);
  expect(hostWindow(all, () => false, 9)).toBe(9);
  expect(hostWindow(all, () => false, 77)).toBe(3);
});

test("no usable window means none, never a popup or a private one", () => {
  expect(hostWindow([win(2, { type: "popup" }), win(1, { incognito: true })], () => false)).toBeNull();
  expect(hostWindow([win(5)], () => true)).toBeNull();
});

test("only the site is kept, never the path of a chat", () => {
  expect(originOf("https://chatgpt.com/c/secret?x=1")).toBe("https://chatgpt.com");
  expect(originOf("about:blank")).toBe("about:blank");
  expect(originOf("")).toBe("");
});

test("a record counts only for a tab we opened that is still on its site", () => {
  const records = [
    { id: 1, agent: "a", origin: "https://chatgpt.com", seen: 0 },
    { id: 2, agent: "a", origin: "https://chatgpt.com", seen: 0 }, // now another site
    { id: 3, agent: "a", origin: "https://chatgpt.com", seen: 0 }, // not in our list
    { id: 4, agent: "a", origin: "https://chatgpt.com", seen: 0 }, // closed
    { id: 5, agent: "", origin: "https://chatgpt.com", seen: 0 },
    { id: 6, agent: "a", origin: "", seen: 0 },
  ];
  const tabs = [
    { id: 1, url: "https://chatgpt.com/c/1" }, { id: 2, url: "https://bank.example/" },
    { id: 3, url: "https://chatgpt.com/" }, { id: 5, url: "https://chatgpt.com/" }, { id: 6, url: "" },
  ];
  expect(provenRecords(records, tabs, (id) => id !== 3).map((r) => r.id)).toEqual([1]);
  for (const junk of [undefined, null, "x", [null]]) expect(provenRecords(junk as any, tabs, () => true)).toEqual([]);
});

test("a silent helper's tab is abandoned; a watched, moved-on or recent one is not", () => {
  const now = SILENT_MS + 10;
  const r = (id: number, seen = 0) => ({ id, agent: "a", origin: "https://x.example", seen });
  const t = (id: number, more = {}) => ({ id, windowId: 7, active: false, url: "https://x.example/p", ...more });
  const got = abandonedTabs([r(1), r(2, now - 5), r(3), r(4), r(5), r(6)],
    [t(1), t(2), t(3, { active: true }), t(4, { url: "https://bank.example/" }), t(5, { active: true, windowId: 70 })],
    (id) => id === 70, now);
  expect(got.map((x) => x.id)).toEqual([1, 5]);
});
