// Helpers in a browser that cannot keep a window in the Dock (27 Dec 2026).
//
// The real dispatcher on a fake browser with a person's window in it. The browser remembers its
// tabs and the extension's storage, so a second worker on the same browser is a reload.
// Run with: bun test tests/background_tabs.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import * as ownerOps from "../extension/owners.js";
import * as leaseOps from "../extension/window-lease.js";
import * as pageOps from "../extension/page-kind.js";
import * as limitOps from "../extension/run-limits.js";
import * as helperOps from "../extension/helper-tabs.js";
import { resolveCommandTab } from "../extension/command-tab.js";
import { batchRefusal } from "../extension/whatsapp-guard.js";
import { domActBatchRefusal } from "../extension/dom-act-guard.js";
import * as tabStateOps from "../extension/tab-state.js";
import * as tabOwnershipOps from "../extension/tab-ownership-guard.js";
import * as cdpGuardOps from "../extension/cdp-guard.js";
import * as urlGuardOps from "../extension/url-guard.js";
import * as dialogOps from "../extension/dialog-watch.js";

const source = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");
const dispatcher = source.slice(0, source.indexOf("// ---------- staying connected"))
  .replace(/^import[\s\S]*?from\s+['"][^'"]+['"];\n/gm, "");
const A = "aaaaaaaaaaaa", B = "bbbbbbbbbbbb", C = "cccccccccccc";
const PERSON = 5, READING = 11, OTHER = 12;
const protocol = "handcium.scoped.v1";

function browser({ minimizes = false, swaps = false, freezes = false, stored = {} as Record<string, unknown>, open = true } = {}) {
  const wins = new Map<number, any>();
  const tabs = new Map<number, any>();
  const store: Record<string, any> = { ...stored };
  const log: string[] = [];
  let failAttach = false;
  let next = 100;
  let on: Record<string, Function[]> = {};
  const event = (name: string) => ({ addListener: (fn: Function) => { (on[name] ??= []).push(fn); } });
  const fire = (name: string, ...args: any[]) => (on[name] || []).forEach((fn) => fn(...args));
  const front = (id: number) => {
    const t = tabs.get(id);
    for (const o of tabs.values()) if (o.windowId === t.windowId) o.active = o.id === id;
    fire("activated", { tabId: id, windowId: t.windowId });
  };
  if (open) {
    wins.set(PERSON, { id: PERSON, type: "normal", state: "normal", focused: true, incognito: false });
    tabs.set(READING, { id: READING, windowId: PERSON, url: "https://person.example/", active: true });
    tabs.set(OTHER, { id: OTHER, windowId: PERSON, url: "https://chatgpt.com/c/theirs", active: false });
  }
  const view = (w: any) => ({ ...w, tabs: [...tabs.values()].filter((t) => t.windowId === w.id).map((t) => ({ ...t })) });
  const addTab = (opts: any) => {
    const tab = { active: false, ...opts, id: next++ };
    const active = tab.active;
    tabs.set(tab.id, tab);
    fire("created", { ...tab });
    if (active) front(tab.id);
    return tab;
  };
  const chrome = {
    runtime: { getURL: (path: string) => "chrome-extension://fixture/" + path },
    alarms: { getAll: async () => [] },
    storage: { local: { get: async () => structuredClone(store), set: async (v: any) => { Object.assign(store, structuredClone(v)); } } },
    debugger: {
      onEvent: event("debug"), onDetach: event("detach"),
      attach: async () => { if (failAttach) throw new Error("attach failed"); },
      sendCommand: async ({ tabId }: any, method: string) => {
        log.push(method + ":" + tabId);
        return method === "Runtime.evaluate" ? { result: { value: tabId } } : {};
      },
      detach: async () => {},
    },
    tabs: {
      onRemoved: event("removed"), onUpdated: event("updated"), onActivated: event("activated"), onCreated: event("created"),
      query: async (q: any = {}) => [...tabs.values()].filter((t) => q.windowId == null || t.windowId === q.windowId).map((t) => ({ ...t })),
      create: async (opts: any) => {
        log.push("tab in " + opts.windowId + (opts.active ? " in front" : ""));
        return { ...addTab({ ...opts, frozen: freezes }) };
      },
      get: async (id: number) => { if (!tabs.has(id)) throw new Error("missing tab"); return { ...tabs.get(id) }; },
      update: async (id: number, change: any) => { await null; if (change.active) { log.push("front:" + id); front(id); } return { ...tabs.get(id) }; },
      reload: async (id: number) => { log.push("reload:" + id); tabs.get(id).frozen = false; },
      remove: async (id: number) => { log.push("close:" + id); tabs.delete(id); fire("removed", id); },
    },
    windows: {
      create: async (opts: any) => {
        log.push("window");
        const id = next++;
        wins.set(id, { id, type: "normal", state: minimizes ? opts.state : "normal", focused: false, incognito: false });
        const born = addTab({ windowId: id, url: opts.url, active: true });
        const answer = view(wins.get(id));
        if (swaps) { tabs.delete(born.id); addTab({ windowId: id, url: opts.url, active: true }); }
        return answer;
      },
      get: async (id: number) => { if (!wins.has(id)) throw new Error("no window"); return view(wins.get(id)); },
      getAll: async () => [...wins.values()].map(view),
      update: async (id: number) => { log.push("focus:" + id); },
      remove: async (id: number) => {
        log.push("close window:" + id);
        wins.delete(id);
        for (const t of [...tabs.values()]) if (t.windowId === id) tabs.delete(t.id);
      },
    },
  };
  let sequence = 0;
  async function worker() {
    on = {};
    const state: any = runInNewContext(dispatcher + `
      const WORKER_STARTED_AT = Date.now(), wakeReason = "fixture", wakingSince = WORKER_STARTED_AT;
      const bridgeLoop = { active: false }, keepAwake = { running: false };
      ;({ run, dispatchPolled, ownedReady, ownedTabs, ownedWindows, owners, guests, ownerSeen, closeAbandoned })
    `, { chrome, navigator: { userAgent: "fixture" }, Map, Set, setTimeout, clearTimeout, ...ownerOps, ...leaseOps, ...pageOps,
      ...helperOps, resolveCommandTab, URL, TextEncoder, ...limitOps, batchRefusal, domActBatchRefusal, ...tabStateOps,
      ...cdpGuardOps, ...tabOwnershipOps, ...urlGuardOps, ...dialogOps });
    await state.ownedReady;
    const ask = (agent: string, type: string, fields: Record<string, unknown> = {}) => {
      const n = ++sequence;
      const receipt = { id: n.toString(16).padStart(12, "0"), lease: n, scopedProtocol: protocol };
      return state.dispatchPolled({ type: protocol, id: receipt.id, lease: n, command: { agent, type, ...fields } },
        async () => ({ status: 200, json: async () => ({ ...receipt, ok: true }) }));
    };
    const open = async (agent: string, url = "https://chatgpt.com/") => {
      const { result: { windowId } } = await ask(agent, "ensure_window");
      return ask(agent, "claim", { windowId, url, active: true });
    };
    return { ...state, ask, open };
  }
  return { wins, tabs, store, log, worker, addTab, fire, failAttach: (v: boolean) => { failAttach = v; } };
}
const cannot = { stored: { canMinimize: false } };
const active = (b: any) => [...b.tabs.values()].filter((t: any) => t.windowId === PERSON && t.active).map((t: any) => t.id);

test("three helpers at once: no window, nothing in front, nothing focused, each its own tab", async () => {
  const b = browser(cannot);
  const w = await b.worker();
  const got = await Promise.all([w.open(A), w.open(B), w.open(C)]);
  expect(got.map((r) => r.ok)).toEqual([true, true, true]);
  const ids = got.map((r) => r.result.tabId);
  expect(new Set(ids).size).toBe(3);
  expect(got.every((r) => r.result.windowId === PERSON)).toBe(true);
  for (const [i, agent] of [A, B, C].entries()) {
    expect((await w.ask(agent, "activate_tab", { tabId: ids[i], requireOwner: true })).result.tabId).toBe(ids[i]);
  }
  expect(b.wins.size).toBe(1);
  expect(active(b)).toEqual([READING]);
  expect(b.log.filter((l) => /window|focus|front/.test(l))).toEqual([]);
  // B can neither use nor close A's tab.
  for (const type of ["eval", "close_tab", "activate_tab"]) {
    const r = await w.ask(B, type, { tabId: ids[0], requireOwner: true, ...(type === "eval" ? { expression: "1" } : {}) });
    expect(r.ok).toBe(false);
  }
  const released = await w.ask(A, "release", { windowId: PERSON });
  expect(released.result.closed).toEqual([ids[0]]);
  expect(released.result.windowRemoved).toBe(false);
  expect([...b.tabs.keys()].sort()).toEqual([READING, OTHER, ids[1], ids[2]].sort());
  expect(w.ownedWindows.has(PERSON)).toBe(false);
});

test("a person's window is never claimable by naming it", async () => {
  const b = browser(cannot);
  const w = await b.worker();
  expect((await w.ask(A, "claim", { windowId: PERSON, url: "https://chatgpt.com/" })).ok).toBe(false);
  await w.open(B);
  expect((await w.ask(A, "claim", { windowId: PERSON, url: "https://chatgpt.com/" })).ok).toBe(false);
  expect((await w.ask(A, "close_tab", { tabId: OTHER, requireOwner: true })).ok).toBe(false);
  expect((await w.run({ type: "close_window", agent: B, windowId: PERSON })).closed).toBe(false);
});

test("an unknown browser is asked once: the window it shows is closed at once and remembered", async () => {
  const b = browser();
  const w = await b.worker();
  const r = await w.open(A);
  expect(r.result.windowId).toBe(PERSON);
  expect(b.wins.size).toBe(1);
  expect(b.store.canMinimize).toBe(false);
  expect((await (await b.worker()).open(B)).ok).toBe(true);
  expect(b.log.filter((l) => l === "window")).toHaveLength(1);
});

test("the test window goes too when the browser swaps its first tab", async () => {
  const b = browser({ swaps: true });
  expect((await (await b.worker()).open(A)).result.windowId).toBe(PERSON);
  expect([...b.wins.keys()]).toEqual([PERSON]);
});

test("a hidden tab is kept awake, and one born frozen is woken before the helper gets it", async () => {
  for (const freezes of [false, true]) {
    const b = browser({ ...cannot, freezes });
    const w = await b.worker();
    const id = (await w.open(A)).result.tabId;
    expect(b.log).toContain("Page.addScriptToEvaluateOnNewDocument:" + id);
    expect(b.log.includes("reload:" + id)).toBe(freezes);
    expect((await w.ask(A, "eval", { tabId: id, requireOwner: true, expression: "1" })).ok).toBe(true);
    expect(b.log.filter((l) => /front|focus|window/.test(l))).toEqual([]);
  }
});

test("where the Dock works, helpers keep their own window there", async () => {
  const b = browser({ minimizes: true });
  const w = await b.worker();
  const r = await w.open(A);
  expect(r.result.windowId).not.toBe(PERSON);
  expect(b.wins.get(r.result.windowId).state).toBe("minimized");
  expect(b.store.canMinimize).toBe(true);
  // After a reload the helper still owns tab and window, and gives both back.
  const again = await b.worker();
  expect((await again.ask(A, "release", { windowId: r.result.windowId })).result.windowRemoved).toBe(true);
  expect([...b.wins.keys()]).toEqual([PERSON]);
});

test("no window open: a clear refusal, not a new window", async () => {
  const b = browser({ ...cannot, open: false });
  const w = await b.worker();
  const r = await w.ask(A, "ensure_window");
  expect(r.result.refused).toBe(true);
  expect(r.result.reason).toContain("no open window");
  await expect(w.run({ type: "create_tab", agent: A, url: "https://a.example/" })).rejects.toThrow("no open window");
  expect(b.log).toEqual([]);
});

test("older callers get the same quiet tab from ensure_window, new_window and create_tab", async () => {
  const b = browser(cannot);
  const w = await b.worker();
  expect((await w.run({ type: "ensure_window", agent: A })).windowId).toBe(PERSON);
  expect((await w.run({ type: "new_window", agent: A })).windowId).toBe(PERSON);
  const t = await w.run({ type: "create_tab", agent: A, url: "https://a.example/", active: true });
  expect(t.windowId).toBe(PERSON);
  await w.run({ type: "activate_tab", agent: A, tabId: t.tabId, focus: true });
  await w.run({ type: "cdp", agent: A, tabId: t.tabId, method: "Page.bringToFront" });
  expect(active(b)).toEqual([READING]);
  expect(b.log.filter((l) => /window|focus|front/i.test(l))).toEqual([]);
});

test("a claim that fails leaves no tab behind", async () => {
  const b = browser(cannot);
  const w = await b.worker();
  b.failAttach(true);
  expect((await w.open(A)).ok).toBe(false);
  expect([...b.tabs.keys()]).toEqual([READING, OTHER]);
  expect(w.ownedTabs.size).toBe(0);
});

test("after a reload the helper keeps its tab and closes it itself", async () => {
  const b = browser(cannot);
  const id = (await (await b.worker()).open(A)).result.tabId;
  const w = await b.worker();
  expect((await w.ask(A, "eval", { tabId: id, requireOwner: true, expression: "1" })).ok).toBe(true);
  expect((await w.ask(B, "close_tab", { tabId: id, requireOwner: true })).ok).toBe(false);
  expect((await w.ask(A, "release")).result.closed).toEqual([id]);
  expect([...b.tabs.keys()]).toEqual([READING, OTHER]);
});

test("a tab whose helper never comes back is closed after fifteen minutes, not before", async () => {
  const b = browser(cannot);
  const id = (await (await b.worker()).open(A)).result.tabId;
  const w = await b.worker();
  expect(await w.closeAbandoned(Date.now() + 14 * 60_000)).toEqual([]);
  expect(await w.closeAbandoned(Date.now() + 16 * 60_000)).toEqual([id]);
  expect([...b.tabs.keys()]).toEqual([READING, OTHER]);
});

test("a stored number that now fits a person's tab gives nobody a right to it", async () => {
  const old = { id: OTHER, agent: A, origin: "https://elsewhere.example", seen: 0 };
  const b = browser({ stored: { canMinimize: false, ownedTabs: [OTHER], tabRecords: [old, { ...old, id: READING, origin: "https://person.example" }] } });
  const w = await b.worker();
  expect((await w.ask(A, "close_tab", { tabId: OTHER, requireOwner: true })).ok).toBe(false);
  expect((await w.ask(A, "close_tab", { tabId: READING, requireOwner: true })).ok).toBe(false);
  expect(await w.closeAbandoned(Date.now() + 1e9)).toEqual([]);
  expect((await w.ask(A, "release")).result.closed).toEqual([]);
  expect([...b.tabs.keys()]).toEqual([READING, OTHER]);
});

test("a helper's tab somebody is reading is not swept away", async () => {
  const b = browser(cannot);
  const w = await b.worker();
  const id = (await w.open(A)).result.tabId;
  for (const t of b.tabs.values()) t.active = t.id === id;
  expect(await w.closeAbandoned(Date.now() + 1e9)).toEqual([]);
});

test("a page's own pop-up becomes ours and the person's tab comes back to the front", async () => {
  const b = browser(cannot);
  const w = await b.worker();
  const id = (await w.open(A)).result.tabId;
  const popup = b.addTab({ windowId: PERSON, openerTabId: id, url: "https://login.example/", active: true });
  await Bun.sleep(1);
  expect(active(b)).toEqual([READING]);
  expect(w.owners.get(popup.id)).toBe(A);
  // A tab the person opens from their own page stays theirs, in front.
  const theirs = b.addTab({ windowId: PERSON, openerTabId: READING, url: "https://news.example/", active: true });
  await Bun.sleep(1);
  expect(active(b)).toEqual([theirs.id]);
  expect(w.ownedTabs.has(theirs.id)).toBe(false);
  // And so does one they open from our tab while looking at it.
  for (const t of b.tabs.values()) t.active = t.id === id;
  b.fire("activated", { tabId: id, windowId: PERSON });
  const clicked = b.addTab({ windowId: PERSON, openerTabId: id, url: "https://more.example/", active: true });
  await Bun.sleep(1);
  expect(active(b)).toEqual([clicked.id]);
  expect(w.ownedTabs.has(clicked.id)).toBe(false);
  expect((await w.ask(A, "release")).result.closed.sort()).toEqual([id, popup.id].sort());
});
