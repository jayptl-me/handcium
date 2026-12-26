// Per-agent window lease at the real dispatcher (15 Dec 2026-P3).
//
// The scoped-cleanup fixture models ONE shared window; this one models many,
// because the lease being proved is exactly that A and B do not share.
// Fake chrome only: no browser, bridge, credentials or network.
//
//   NC3  every windows.create from a scoped ensure is focused:false
//   NC5  concurrent duplicate ensure_window calls from one agent create one
//        window; two agents never land in the same window
//   NC6  a third helper is refused at cap 2, a scoped create_tab into another
//        agent's leased window is refused, and releasing A frees C's slot
//
// Run with: bun test tests/window_isolation.test.ts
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
const boundary = source.indexOf("// ---------- staying connected");
if (boundary < 0) throw new Error("cannot isolate the dispatcher from the live poller");
const dispatcher = source.slice(0, boundary).replace(/^import[\s\S]*?from\s+['"][^'"]+['"];\n/gm, "");

const A = "aaaaaaaaaaaa";
const B = "bbbbbbbbbbbb";
const C = "cccccccccccc";
const protocol = "handcium.scoped.v1";

async function fixture() {
  type FakeTab = { id: number; windowId: number; url: string; active?: boolean };
  type FakeWin = { id: number; focused: boolean };
  const wins = new Map<number, FakeWin>();
  const tabs = new Map<number, FakeTab>();
  const createdWindows: Record<string, unknown>[] = [];
  const createdTabs: Record<string, unknown>[] = [];
  const removedWindows: number[] = [];
  let nextWin = 70;
  let nextTab = 100;
  const event = { addListener() {} };
  const tabsIn = (wid: number) => [...tabs.values()].filter((t) => t.windowId === wid);
  const winView = (w: FakeWin) => ({ id: w.id, focused: w.focused, tabs: tabsIn(w.id).map((t) => ({ ...t })) });
  const chrome = {
    runtime: { getURL: (path: string) => "chrome-extension://fixture/" + path },
    alarms: { getAll: async () => [] },
    storage: { local: { get: async () => ({}), set: async () => {} } },
    debugger: {
      onEvent: event, onDetach: event,
      attach: async () => {},
      sendCommand: async ({ tabId }: { tabId: number }, method: string) =>
        method === "Runtime.evaluate" ? { result: { value: tabId } } : { target: tabId },
      detach: async () => {},
    },
    tabs: {
      onRemoved: event, onUpdated: event, onActivated: event, onCreated: event,
      query: async (q: { windowId?: number } = {}) =>
        [...tabs.values()].filter((t) => q.windowId == null || t.windowId === q.windowId).map((t) => ({ ...t })),
      create: async (opts: { windowId: number; url?: string; active?: boolean }) => {
        if (!wins.has(opts.windowId)) throw new Error("no such window: " + opts.windowId);
        createdTabs.push({ ...opts });
        const tab: FakeTab = { id: nextTab++, windowId: opts.windowId, url: opts.url || "", active: opts.active };
        tabs.set(tab.id, tab);
        return { ...tab };
      },
      get: async (id: number) => {
        const t = tabs.get(id);
        if (!t) throw new Error("missing tab");
        return { ...t };
      },
      remove: async (id: number) => { tabs.delete(id); },
    },
    windows: {
      create: async (opts: Record<string, unknown>) => {
        createdWindows.push({ ...opts });
        const id = nextWin++;
        const win: FakeWin = { id, focused: opts.focused === true };
        wins.set(id, win);
        const tab: FakeTab = { id: nextTab++, windowId: id, url: String(opts.url || "") };
        tabs.set(tab.id, tab);
        return { id, state: opts.state, focused: win.focused, tabs: [{ ...tab }] };
      },
      get: async (id: number) => {
        const w = wins.get(id);
        if (!w) throw new Error("no such window: " + id);
        return winView(w);
      },
      getAll: async () => [...wins.values()].map(winView),
      remove: async (id: number) => {
        removedWindows.push(id);
        wins.delete(id);
        for (const t of tabsIn(id)) tabs.delete(t.id);
      },
    },
  };
  const state: any = runInNewContext(dispatcher + `
    const WORKER_STARTED_AT = Date.now(), wakeReason = "fixture", wakingSince = WORKER_STARTED_AT;
    const bridgeLoop = { active: false }, keepAwake = { running: false };
    ;({ run, dispatchPolled, ownedReady, ownedTabs, ownedWindows, owners, windowOwners, attached, lastTabFor })
  `, { chrome, navigator: { userAgent: "fixture" }, Map, Set, ...ownerOps, ...leaseOps, ...pageOps, ...helperOps, resolveCommandTab,
    URL, TextEncoder, setTimeout, clearTimeout, ...limitOps, batchRefusal, domActBatchRefusal, ...tabStateOps, ...cdpGuardOps, ...tabOwnershipOps, ...urlGuardOps, ...dialogOps });
  await state.ownedReady;

  let sequence = 0;
  async function request(agent: string, type: string, fields: Record<string, unknown> = {}) {
    const idx = ++sequence;
    const receipt = { id: idx.toString(16).padStart(12, "0"), lease: idx, scopedProtocol: protocol };
    const wire = { type: protocol, id: receipt.id, lease: idx, command: { agent, type, ...fields } };
    const reply = await state.dispatchPolled(wire, async (path: string, body: unknown) => {
      expect(path).toBe("/ack");
      expect(body).toEqual(receipt);
      return { status: 200, json: async () => ({ ...receipt, ok: true }) };
    });
    return reply;
  }
  const addTab = (windowId: number, url: string) => {
    const tab: FakeTab = { id: nextTab++, windowId, url };
    tabs.set(tab.id, tab);
    return tab;
  };
  return { ...state, wins, tabs, createdWindows, createdTabs, removedWindows, request, addTab, tabsIn };
}

test("NC5+NC3: concurrent A/B ensure_window lease distinct windows, one create per agent, every create unfocused", async () => {
  const f = await fixture();
  const [a1, a2, b1] = await Promise.all([
    f.request(A, "ensure_window"),
    f.request(A, "ensure_window"),
    f.request(B, "ensure_window"),
  ]);
  for (const r of [a1, a2, b1]) expect(r.ok).toBe(true);
  expect(a1.result.windowId).toBe(a2.result.windowId);       // duplicate ensure is idempotent
  expect(b1.result.windowId).not.toBe(a1.result.windowId);   // B never lands in A's window
  expect(f.createdWindows).toHaveLength(2);                  // exactly one create per agent
  expect(f.createdWindows.every((o: any) => o.focused === false)).toBe(true); // NC3
  expect(f.windowOwners.get(a1.result.windowId)).toBe(A);
  expect(f.windowOwners.get(b1.result.windowId)).toBe(B);
});

test("NC6: a third helper is refused at cap 2; releasing A (parked start page left) frees a slot for C", async () => {
  const f = await fixture();
  const a = await f.request(A, "ensure_window");
  const b = await f.request(B, "ensure_window");
  expect(a.ok && b.ok).toBe(true);
  const refused = await f.request(C, "ensure_window");
  expect(refused.result.refused).toBe(true);
  expect(refused.result.reason).toContain("capacity (2)");

  // A claims its tab, Dia parks a start page beside it, then A releases. The
  // kept window is given back through releaseWindow, freeing the lease slot.
  const claimed = await f.request(A, "claim", { windowId: a.result.windowId, url: "https://a.example/", active: false });
  expect(claimed.ok).toBe(true);
  f.addTab(a.result.windowId, "chrome://start-page/7FA3C0C5");
  const released = await f.request(A, "release", { windowId: a.result.windowId });
  expect(released.result.closed).toContain(claimed.result.tabId);
  expect(released.result.windowRemoved).toBe(true);
  expect(f.windowOwners.has(a.result.windowId)).toBe(false);
  expect(f.removedWindows).toContain(a.result.windowId);

  const c = await f.request(C, "ensure_window");
  expect(c.ok).toBe(true);
  expect(c.result.refused).toBeUndefined();
  expect(c.result.windowId).not.toBe(b.result.windowId);
  expect(f.windowOwners.get(c.result.windowId)).toBe(C);
});

test("NC6: scoped create_tab refuses another agent's leased window and the unnamed fallback", async () => {
  const f = await fixture();
  const a = await f.request(A, "ensure_window");
  const b = await f.request(B, "ensure_window");
  const winA = a.result.windowId, winB = b.result.windowId;
  const tabsInB = f.tabsIn(winB).length;

  // Into B's window: refused before any tab is made.
  await expect(f.run({ type: "create_tab", agent: A, requireOwner: true, windowId: winB,
    url: "https://a.example/", active: false })).rejects.toThrow(/leased/);
  // With no window named: the first-owned-window fallback is gone for scoped calls.
  await expect(f.run({ type: "create_tab", agent: A, requireOwner: true,
    url: "https://a.example/", active: false })).rejects.toThrow(/leased/);
  expect(f.tabsIn(winB)).toHaveLength(tabsInB);

  // Into A's own leased window: allowed, owned by A, created inactive.
  const created = await f.run({ type: "create_tab", agent: A, requireOwner: true, windowId: winA,
    url: "https://a.example/", active: false });
  expect(created.windowId).toBe(winA);
  expect(f.owners.get(created.tabId)).toBe(A);
  expect(f.createdTabs.at(-1)?.active).toBe(false);
});

test("scoped claim into another agent's leased window is refused", async () => {
  const f = await fixture();
  const a = await f.request(A, "ensure_window");
  await f.request(B, "ensure_window");
  const cross = await f.request(B, "claim", { windowId: a.result.windowId, url: "https://b.example/", active: false });
  expect(cross.ok).toBe(false);
  expect(cross.error).toContain("leased");
});

test("windowOwners is ephemeral: an in-memory Map beside ownedWindows, never written by saveOwned", () => {
  expect(source).toContain("const windowOwners = new Map()");
  const start = source.indexOf("function saveOwned()");
  expect(start).toBeGreaterThan(-1);
  const block = source.slice(start, source.indexOf("\n}", start));
  expect(block).toContain("ownedWindows: [...ownedWindows]");
  expect(block).not.toContain("windowOwners");
});
