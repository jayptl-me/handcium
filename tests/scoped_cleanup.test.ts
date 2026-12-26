// Run the real dispatcher with inert chrome APIs, not a second copy of the release algorithm.
// No browser, bridge, credentials or network. ACK and debugger calls use fakes.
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

async function fixture(initial: [number, string][] = [[1, "A"], [2, "B"]]) {
  const calls: string[] = [];
  const ids = new Set(initial.map(([id]) => id));
  let nextTab = 100;
  let nextWin = 70;
  const tabWindow = new Map<number, number>();
  const createdWindows: Record<string, unknown>[] = [];
  const createdWindowIds = new Set<number>();
  const lookups: number[] = [];
  const urls = new Map<number, string>();
  const liveTab = (id: number) => ({
    id, windowId: tabWindow.get(id) ?? 7, url: urls.get(id) ?? "https://example.invalid/" + id, status: "complete",
  });
  const failures = new Set<string>();
  const debuggerCalls: { tabId: number; method: string; params: Record<string, unknown> }[] = [];
  const responses = new Map<string, unknown>();
  const hooks = { afterDetach: () => {}, afterSend: () => {}, focused: false, missingTabs: false,
    beforeEvalReply: async (_tabId: number) => {} };
  const event = { addListener() {} };
  const heard: ((...args: unknown[]) => void)[] = [];
  const check = (name: string) => { if (failures.has(name)) throw new Error(name); };
  const chrome = {
    runtime: { getURL: (path: string) => "chrome-extension://fixture/" + path },
    alarms: { getAll: async () => [] },
    storage: { local: { get: async () => ({}), set: async () => {} } },
    debugger: {
      onEvent: { addListener: (fn: any) => heard.push(fn) }, onDetach: event,
      attach: async ({ tabId }: {tabId: number}) => {
        calls.push("attach:" + tabId); check("attach");
      },
      sendCommand: async ({ tabId }: {tabId: number}, method: string, params: Record<string, unknown> = {}) => {
        calls.push(method + ":" + tabId);
        debuggerCalls.push({ tabId, method, params });
        hooks.afterSend();
        const mock = responses.get(method);
        if (typeof mock === "function") return mock(params);
        if (responses.has(method)) return mock;
        if (method === "Accessibility.getFullAXTree") return { nodes: [] };
        if (method === "Runtime.evaluate") {
          await hooks.beforeEvalReply(tabId);
          return { result: { value: tabId } };
        }
        return { target: tabId };
      },
      detach: async ({ tabId }: {tabId: number}) => {
        calls.push("detach:" + tabId);
        check("detach");
        hooks.afterDetach();
      },
    },
    tabs: {
      onRemoved: event, onUpdated: event, onActivated: event, onCreated: event, query: async () => [...ids].map(liveTab),
      create: async ({ windowId, url }: {windowId: number; url: string}) => {
        calls.push("create:" + windowId);
        if (windowId !== 7 && !createdWindowIds.has(windowId)) throw new Error("not a managed window");
        const id = nextTab++;
        ids.add(id);
        tabWindow.set(id, windowId);
        urls.set(id, url);
        return liveTab(id);
      },
      get: async (id: number) => {
        lookups.push(id);
        check("get-tab");
        if (!ids.has(id)) throw new Error("missing tab");
        return liveTab(id);
      },
      remove: async (id: number) => {
        calls.push("tab:" + id); check("remove-tab"); ids.delete(id); tabWindow.delete(id);
      },
    },
    windows: {
      create: async (opts: Record<string, unknown>) => {
        createdWindows.push({ ...opts });
        const id = nextWin++;
        createdWindowIds.add(id);
        const tabId = nextTab++;
        ids.add(tabId);
        tabWindow.set(tabId, id);
        urls.set(tabId, String(opts.url || ""));
        return { id, state: opts.state, focused: opts.focused === true, tabs: [liveTab(tabId)] };
      },
      get: async (id: number) => {
        check("get-window");
        if (id !== 7 && !createdWindowIds.has(id)) throw new Error("foreign window");
        if (id === 7) return { id, focused: hooks.focused,
          tabs: hooks.missingTabs ? undefined : [...ids].map(id => ({ id, windowId: 7 })) };
        return { id, focused: false,
          tabs: [...ids].filter(t => tabWindow.get(t) === id).map(t => ({ id: t, windowId: id })) };
      },
      remove: async (id: number) => {
        calls.push("window:" + id); check("remove-window");
        if (id === 7) ids.clear();
        else for (const t of [...ids].filter(t => tabWindow.get(t) === id)) { ids.delete(t); tabWindow.delete(t); }
      },
    },
  };
  const state = runInNewContext(dispatcher + `
    const WORKER_STARTED_AT = Date.now(), wakeReason = "fixture", wakingSince = WORKER_STARTED_AT;
    const bridgeLoop = { active: false }, keepAwake = { running: false };
    ;({ run, dispatchPolled, ownedReady, ownedTabs, ownedWindows, owners, windowOwners, attached, lastTabFor,
        current: () => attachedTabId, select: id => { attachedTabId = lastTabId = id; } })
  `, { chrome, navigator: { userAgent: "fixture" }, Map, Set, ...ownerOps, ...leaseOps, ...pageOps, ...helperOps, resolveCommandTab,
    URL, TextEncoder, setTimeout, ...limitOps, batchRefusal, domActBatchRefusal, ...tabStateOps, ...cdpGuardOps, ...tabOwnershipOps, ...urlGuardOps, ...dialogOps });
  await state.ownedReady;
  state.ownedWindows.add(7);
  for (const [id, agent] of initial) {
    state.ownedTabs.add(id);
    state.owners.set(id, agent);
    state.attached.set(id, true);
    state.lastTabFor.set(agent, id);
    state.select(id);
  }
  const emit = (...args: unknown[]) => heard.forEach((fn) => fn(...args));
  return { ...state, event: emit, calls, ids, failures, hooks, lookups, urls, debuggerCalls, responses, createdWindows };
}

test("release A does not detach B or close the user's page; retry is inert", async () => {
  const f = await fixture();
  f.ids.add(99);
  const release = { type: "release", agent: "A", windowId: 7 };
  const result = await f.run(release);
  expect(result.closed).toEqual([1]);
  expect(result.detached).toEqual([1]);
  expect(result.failedToClose).toEqual([]);
  expect(result.sharedWith).toEqual([2]);
  expect(result.windowRemoved).toBe(false);
  expect(f.attached.has(2)).toBe(true);
  expect(f.lastTabFor.get("B")).toBe(2);
  expect(f.current()).toBe(2);
  expect(f.lastTabFor.has("A")).toBe(false);
  expect(f.ownedWindows.has(7)).toBe(true);
  expect((await f.run(release)).closed).toEqual([]);
  expect(f.calls).toEqual(["detach:1", "tab:1"]);
  expect([...f.ids]).toEqual([2, 99]);
});

test("empty, anonymous and reserved agents cannot trigger cleanup, even in a batch", async () => {
  const f = await fixture();
  for (const agent of [undefined, null, "", " ", 42, "recovered"]) {
    for (const type of ["release", "detach", "close_tab", "close_window"]) {
      await expect(f.run({ agent, type, tabId: 1, windowId: 7 })).rejects.toThrow();
    }
  }
  const batch = await f.run({ type: "batch", agent: "A", cmds: [{ type: "detach", agent: "B", tabId: 2 }] });
  expect(batch.steps[0].ok).toBe(false);
  expect(f.calls).toEqual([]);
});

test("explicit detach and close require this exact owner; mixed windows are never removed", async () => {
  const f = await fixture();
  for (const type of ["detach", "close_tab"]) {
    await expect(f.run({ type, agent: "A", tabId: 2 })).rejects.toThrow();
  }
  expect((await f.run({ type: "close_window", agent: "A", windowId: 7 })).closed).toBe(false);
  expect(f.lastTabFor.get("A")).toBe(1);
  expect((await f.run({ type: "detach", agent: "A" })).detached).toEqual([1]);
  expect((await f.run({ type: "detach", agent: "A", tabId: 1 })).detached).toEqual([]);
  expect(f.calls).toEqual(["detach:1"]);
  expect(f.owners.get(1)).toBe("A");
  expect(f.attached.has(2)).toBe(true);
});

test("recovered tabs are reported, not live leases", async () => {
  const f = await fixture([[1, "A"], [2, "recovered"]]);
  const result = await f.run({ type: "release", agent: "A", includeRecovered: true });
  expect(result.unattributed).toEqual([2]);
  expect(f.calls).toEqual(["detach:1", "tab:1"]);
  expect(f.attached.has(2)).toBe(true);
});

test("ACP attach proves the exact current owner, never a legacy or recovered tab", async () => {
  const f = await fixture([[1, "A"], [2, "B"], [3, "recovered"]]);
  const cmd = { type: "attach", agent: "A", requireOwner: true };
  for (const tabId of [undefined, 2, 3, 99]) {
    await expect(f.run({ ...cmd, tabId })).rejects.toThrow();
  }
  expect(f.current()).toBe(3);
  expect(f.lastTabFor.get("A")).toBe(1);
  const verified = await f.run({ ...cmd, tabId: 1 });
  expect(verified.ownerVerified).toBe(true);
  expect(verified.tabId).toBe(1);
  const legacy = await f.run({ type: "attach", agent: "A", tabId: 1 });
  expect(legacy.ownerVerified).toBeUndefined();
  f.owners.clear();
  ownerOps.adoptUnattributed(f.ownedTabs, f.owners);
  await expect(f.run({ ...cmd, tabId: 1 })).rejects.toThrow();
  expect(f.calls).toEqual([]);
});

test("the worker advertises scoped commands and checks named ACP tabs before dispatch", async () => {
  const f = await fixture([[1, "A"], [2, "B"], [3, "recovered"]]);
  expect((await f.run({ type: "status" })).scopedBrowserCommands).toBe(true);
  const scoped = { agent: "A", requireOwner: true };
  f.attached.delete(2); // auto-attach must not run before the rejection
  for (const type of ["eval", "cdp", "network", "tab_go", "activate_tab", "close_tab"]) {
    for (const tabId of [2, 3, 99]) {
      await expect(f.run({ ...scoped, type, tabId })).rejects.toThrow("owned by this session");
    }
  }
  expect(f.lastTabFor.get("A")).toBe(1);
  expect(f.calls).toEqual([]);
  const result = await f.run({ ...scoped, type: "cdp", tabId: 1, method: "Page.reload" });
  expect(result.result.target).toBe(1);
  const attempt = await f.run({ ...scoped, type: "batch", tabId: 1,
    cmds: [{ type: "cdp", tabId: 3, agent: "recovered", requireOwner: false, method: "Page.reload" }] });
  expect(attempt.steps[0].ok).toBe(false);
  expect(f.calls).toEqual(["Page.reload:1"]);
});

test("failed tab or window close retains the exact lease; a retry can finish", async () => {
  for (const shared of [true, false]) {
    const f = await fixture(shared ? [[1, "A"], [2, "B"]] : [[1, "A"]]);
    f.failures.add(shared ? "remove-tab" : "remove-window");
    const result = await f.run({ type: "release", agent: "A", windowId: 7 });
    expect(result.failedToClose).toEqual([1]);
    expect(result.closed).toEqual([]);
    expect(result.detached).toEqual([1]);
    expect(result.windowRemoved).toBe(false);
    expect(f.owners.get(1)).toBe("A");
    expect(f.ownedTabs.has(1)).toBe(true);
    expect(f.ownedWindows.has(7)).toBe(true);
    f.failures.clear();
    // Exit release has no saved windowId. The live tab, not the request, proves the lease.
    expect((await f.run({ type: "release", agent: "A" })).closed).toEqual([1]);
    expect(f.ownedTabs.has(1)).toBe(false);
    expect(f.ownedWindows.has(7)).toBe(shared);
    expect(f.attached.has(2)).toBe(shared);
  }
});

test("read failures and missing populated tabs never become an empty window", async () => {
  for (const failure of ["get-tab", "get-window", "missing-tabs"]) {
    const f = await fixture([[1, "A"]]);
    f.failures.add(failure);
    f.hooks.missingTabs = failure === "missing-tabs";
    await expect(f.run({ type: "close_tab", agent: "A", tabId: 1 })).rejects.toThrow();
    expect((await f.run({ type: "release", agent: "A" })).failedToClose).toEqual([1]);
    expect(f.calls).toEqual([]);
    expect(f.owners.get(1)).toBe("A");
    expect(f.ownedWindows.has(7)).toBe(true);
  }
});

test("failed debugger detach is not reported as success or followed by a close", async () => {
  const f = await fixture();
  f.failures.add("detach");
  const result = await f.run({ type: "release", agent: "A" });
  expect(result.detached).toEqual([]);
  expect(result.failedToDetach).toEqual([1]);
  expect(result.failedToClose).toEqual([1]);
  expect(f.attached.has(1)).toBe(true);
  expect(f.owners.get(1)).toBe("A");
  expect(f.calls).toEqual(["detach:1"]);
});

test("a sibling arriving during detach prevents the final-window close", async () => {
  const f = await fixture([[1, "A"]]);
  f.hooks.afterDetach = () => { f.ids.add(99); };
  await f.run({ type: "release", agent: "A" });
  expect(f.calls).toEqual(["detach:1", "tab:1"]);
  expect([...f.ids]).toEqual([99]);
});

test("explicit single-tab cleanup works for the owner and leaves their other tab attached", async () => {
  const f = await fixture([[1, "A"], [2, "A"]]);
  expect((await f.run({ type: "close_tab", agent: "A", tabId: 1 })).closed).toBe(1);
  expect(f.calls).toEqual(["detach:1", "tab:1"]);
  expect(f.attached.has(2)).toBe(true);
  expect(f.lastTabFor.get("A")).toBe(2);
});

test("explicit private-window closure commits state only once the browser accepts", async () => {
  const f = await fixture([[1, "A"]]);
  const cmd = { type: "close_window", agent: "A", windowId: 7 };
  f.hooks.focused = true;
  expect((await f.run(cmd)).closed).toBe(false);
  expect(f.calls).toEqual([]);
  f.hooks.focused = false;
  f.failures.add("remove-window");
  await expect(f.run(cmd)).rejects.toThrow();
  expect(f.owners.get(1)).toBe("A");
  expect(f.ownedWindows.has(7)).toBe(true);
  expect(f.attached.has(1)).toBe(true);
  f.failures.clear();
  expect((await f.run(cmd)).closed).toBe(true);
  expect(f.owners.has(1)).toBe(false);
  expect(f.ownedWindows.has(7)).toBe(false);
});

const protocol = "handcium.scoped.v1";
const lease = { id: "0a0b0c0d0e0f", lease: 17, scopedProtocol: protocol };
const poll = (command: unknown) => ({ type: protocol, id: lease.id, lease: lease.lease, command });
const ack = async () => ({ status: 200, json: async () => ({ ...lease, ok: true }) });
const tabA = { agent: "A", tabId: 1, requireOwner: true };

test("scoped poll, ACK and result carry the same exact lease and protocol", async () => {
  const f = await fixture();
  const acks: unknown[] = [];
  const result = await f.dispatchPolled(poll({ type: "attach", ...tabA }), (path: string, body: unknown) => {
    acks.push([path, body]); return ack();
  });
  expect(source).toContain("pollPath(");
  expect(acks).toEqual([["/ack", lease]]);
  expect(result).toEqual({ ...lease, ok: true, result: { tabId: 1, already: true, ownerVerified: true } });
  const released = await f.dispatchPolled(poll({ type: "release", agent: "A", why: "idle" }), ack);
  expect(released).toEqual({ ...lease, ok: true,
    result: { closed: [1], detached: [1], failedToClose: [], failedToDetach: [], unattributed: [] } });
  expect(f.calls).toEqual(["detach:1", "tab:1"]);
  expect(f.attached.has(2)).toBe(true);
});

test("missing, legacy or mismatched ACKs cannot dispatch a scoped command", async () => {
  const f = await fixture();
  const cmd = poll({ type: "close_tab", ...tabA });
  for (const response of [null, { status: 404 }, { status: 409 }, { status: 200 },
    ...[{}, { ok: true }, { ...lease, ok: false }, { ...lease, ok: true, lease: 16 },
      { ...lease, ok: true, id: "different" }, { ...lease, ok: true, scopedProtocol: "old" }]
      .map(body => ({ status: 200, json: async () => body }))]) {
    expect(await f.dispatchPolled(cmd, async () => response)).toBeNull();
  }
  expect(await f.dispatchPolled({ ...cmd, lease: 0 }, ack)).toBeNull();
  expect(await f.dispatchPolled({ ...cmd, id: "" }, ack)).toBeNull();
  expect(f.lookups).toEqual([]);
  expect(f.calls).toEqual([]);
});

test("old dispatch sees no auto-attach target; the new poller refuses downgraded cleanup", async () => {
  const f = await fixture();
  f.attached.delete(1);
  const wire = poll({ type: "attach", ...tabA });
  expect(Object.keys(wire).sort()).toEqual(["command", "id", "lease", "type"]);
  // run() is the unwrapping-free path used by the old poller.
  await expect(f.run(wire)).rejects.toThrow("command has no agent and names no tab");
  for (const op of [{ type: "attach", ...tabA }, { type: "release", agent: "A" },
    { type: "batch", cmds: [{ type: "detach", agent: "A" }] }, { ...wire, type: "handcium.scoped.v2", tabId: 1 }]) {
    const res = await f.dispatchPolled({ ...op, id: lease.id }, async () => ({ status: 404 }));
    expect(res.ok).toBe(false);
    expect(res.scopedProtocol).toBeUndefined();
  }
  expect(f.lookups).toEqual([]);
  expect(f.calls).toEqual([]);
});

test("invalid envelopes and foreign or recovered owners fail before any lookup", async () => {
  const f = await fixture([[1, "A"], [2, "B"], [3, "recovered"]]);
  const op = { type: "attach", ...tabA };
  for (const wire of [{ ...poll(op), tabId: 2 }, { ...poll(op), agent: "B" }, poll(null),
    poll({ ...op, id: lease.id }), poll({ ...op, lease: 1 }), poll(poll(op)),
    poll({ ...op, agent: " A" }), poll({ ...op, agent: "" }), poll({ ...op, agent: "recovered" }),
    poll({ ...op, requireOwner: false }), poll({ type: "attach", agent: "A", tabId: 1 }),
    poll({ ...op, tabId: 0 }), poll({ ...op, tabId: 2 }), poll({ ...op, tabId: 3 }),
    poll({ ...op, tabId: 2, force: true }), poll({ type: "release", agent: "A", includeRecovered: true }),
    poll({ type: "activate_tab", ...tabA, focus: true }), poll({ type: "claim", agent: "A" }),
    poll({ type: "claim", agent: "A", windowId: 7, url: "file:///blocked" })]) {
    const r = await f.dispatchPolled(wire, ack);
    expect(r).toMatchObject({ ...lease, ok: false });
    expect(typeof r.error).toBe("string");
  }
  expect(f.lookups).toEqual([]);
  expect(f.calls).toEqual([]);
});

test("request, console and dialog history stays with the tab and agent that own it", async () => {
  const f = await fixture([[1, "A"], [2, "B"]]);
  for (const [tab, who] of [[1, "A"], [2, "B"]] as const) {
    f.event({ tabId: tab }, "Network.requestWillBeSent",
      { requestId: "r" + tab, type: "Fetch", request: { url: "https://x.test/" + who, method: "GET", headers: { Cookie: "s=" + who } } });
    f.event({ tabId: tab }, "Runtime.consoleAPICalled", { type: "log", args: [{ value: "hello " + who }] });
  }
  f.select(2);
  const send = async (op: any) => f.dispatchPolled(poll(op), ack);
  const net = await send({ ...tabA, type: "network", limit: 500 });
  expect(net.result).toMatchObject({ tabId: 1, ownerVerified: true, count: 1, requests: [{ requestId: "r1", url: "https://x.test/A" }] });
  expect(JSON.stringify(net)).not.toContain("Cookie");
  expect((await send({ ...tabA, type: "network", headers: true })).ok).toBe(false);
  expect((await send({ ...tabA, type: "console", limit: 500 })).result).toMatchObject({ total: 1, entries: [{ text: "hello A" }] });
  f.responses.set("Network.getResponseBody", { body: "answer", base64Encoded: false });
  expect((await send({ ...tabA, type: "body", requestId: "r1" })).result).toMatchObject({ tabId: 1, body: "answer" });
  expect((await send({ ...tabA, type: "body", requestId: "r2" })).ok).toBe(false);
  expect((await send({ ...tabA, type: "dialog", accept: false })).result).toMatchObject({ handled: true, tabId: 1 });
  for (const type of ["network", "console", "dialog"]) expect((await send({ ...tabA, tabId: 2, type })).ok).toBe(false);
  expect(f.calls).toEqual(["Network.getResponseBody:1", "Page.handleJavaScriptDialog:1"]);
});

test("a click that opens a dialog returns at once, and the page takes only an answer until then", async () => {
  const f = await imageFixture();
  const shown = await f.dispatch("snapshot", { max: 2 });
  f.responses.set("Runtime.callFunctionOn", () => {
    setTimeout(() => f.event({ tabId: 1 }, "Page.javascriptDialogOpening", { type: "confirm", message: "Sure?", url: "https://x.test/" }), 5);
    return new Promise(() => {});
  });
  const click = await f.dispatch("uid_click", { snapshotId: shown.id, backendNodeId: 23 });
  expect(click.result).toMatchObject({ tabId: 1, ownerVerified: true, clicked: true, dialog: { type: "confirm", message: "Sure?" } });
  expect((await f.dispatch("snapshot", { max: 2 })).error).toContain("handle_dialog");
  expect((await f.dispatch("dialog", { accept: false })).result).toMatchObject({ handled: true });
  expect((await f.dispatch("snapshot", { max: 2 })).ok).toBe(true);
});

test("a drag takes fewer steps in a browser that answers slowly", async () => {
  const f = await imageFixture();
  const both = await f.dispatch("snapshot", { max: 2 });
  f.responses.set("Input.dispatchMouseEvent", () => new Promise((done) => setTimeout(() => done({}), 400)));
  expect((await f.dispatch("uid_drag", { snapshotId: both.id, backendNodeId: 23, toNodeId: 24 })).ok).toBe(true);
  const moves = f.debuggerCalls.filter((c: any) => c.params.type === "mouseMoved");
  expect(moves.length).toBeLessThan(9);
  const last = f.debuggerCalls.find((c: any) => c.params.type === "mouseReleased")!;
  expect([moves.at(-1)!.params.x, moves.at(-1)!.params.y]).toEqual([last.params.x, last.params.y]);
}, 15_000);

test("a drag drops on the named element and always lets go of the mouse", async () => {
  const f = await imageFixture();
  const both = await f.dispatch("snapshot", { max: 2 });
  const op = { snapshotId: both.id, backendNodeId: 23, toNodeId: 24 };
  expect((await f.dispatch("uid_drag", { ...op, toNodeId: 23 })).ok).toBe(false);
  expect((await f.dispatch("uid_drag", { ...op, toNodeId: 99 })).ok).toBe(false);
  const done = await f.dispatch("uid_drag", op);
  expect(done.result).toMatchObject({ tabId: 1, ownerVerified: true, dragged: true, toNodeId: 24 });
  const mouse = () => f.debuggerCalls.filter((c: any) => c.method === "Input.dispatchMouseEvent").map((c: any) => c.params.type);
  expect(mouse().filter((t: string) => t !== "mouseMoved")).toEqual(["mousePressed", "mouseReleased"]);
  expect((await f.dispatch("uid_drag", op)).ok).toBe(false);

  const again = await f.dispatch("snapshot", { max: 2 });
  f.debuggerCalls.length = 0;
  let moves = 0;
  f.hooks.afterSend = () => { if (mouse().length > 3 && !moves++) throw new Error("page went away"); };
  expect((await f.dispatch("uid_drag", { ...op, snapshotId: again.id })).ok).toBe(false);
  expect(mouse().at(-1)).toBe("mouseReleased");
  expect(f.debuggerCalls.slice(-2).map((c: any) => [c.method, c.params])).toEqual([
    ["Input.setInterceptDrags", { enabled: false }], ["Emulation.setFocusEmulationEnabled", { enabled: false }],
  ]);
});

test("a hidden tab stays awake until it has its own size back", async () => {
  const f = await imageFixture();
  const sizes = ["390x844", "390x844", "390x844", "740x481"];
  f.responses.set("Runtime.evaluate", () => ({ result: { value: sizes.length > 1 ? sizes.shift() : sizes[0] } }));
  f.debuggerCalls.length = 0;
  expect((await f.dispatch("cdp", { method: "Emulation.clearDeviceMetricsOverride" })).ok).toBe(true);
  expect(sizes).toEqual(["740x481"]);
  const calls = f.debuggerCalls.map((c: any) => c.params.enabled ?? c.method);
  expect(calls[0]).toBe(true);
  expect(calls.at(-1)).toBe(false);
  expect(calls.indexOf("Emulation.clearDeviceMetricsOverride")).toBe(2);
});

test("a script gets only elements from the current snapshot", async () => {
  const f = await imageFixture();
  const op = { snapshotId: f.uid.snapshotId, expression: "(el, n) => el.id + n", args: [{ node: 23 }, { value: 2 }] };
  for (const bad of [{ args: [{ node: 24 }] }, { args: [{ value: 1 }] }, { args: [{ node: 23, value: 1 }] }, { snapshotId: "00000000ffff" }]) {
    expect((await f.dispatch("uid_eval", { ...op, ...bad })).ok).toBe(false);
  }
  expect((await f.dispatch("uid_eval", op)).result).toMatchObject({ tabId: 1, ownerVerified: true, value: 1 });
  expect(f.debuggerCalls.find((c: any) => c.method === "Runtime.callFunctionOn").params.arguments).toEqual([{ objectId: "node-23" }, { value: 2 }]);
  expect(f.calls.at(-1)).toBe("Runtime.releaseObject:1");
});

test("a file goes only into an element from the current snapshot", async () => {
  const f = await imageFixture();
  expect((await f.dispatch("upload_file", { ...f.uid, backendNodeId: 24, files: ["/tmp/a.txt"] })).ok).toBe(false);
  expect((await f.dispatch("upload_file", { ...f.uid, files: ["/tmp/a.txt", "/tmp/b.txt"] })).ok).toBe(false);
  expect((await f.dispatch("upload_file", { ...f.uid, files: ["/tmp/a.txt"] })).result)
    .toMatchObject({ uploaded: true, tabId: 1, ownerVerified: true });
  expect(f.debuggerCalls.at(-1)).toMatchObject({ method: "DOM.setFileInputFiles", params: { files: ["/tmp/a.txt"], backendNodeId: 23 } });
});

test("pooled buffers, unrestricted debugger commands and unreviewed operations fail closed", async () => {
  const f = await fixture();
  const ops = [
    ...["body", "last_dialog", "uid_drag", "upload_file", "record", "shot", "batch", "dom_read"]
      .map(type => ({ ...tabA, type })),
    ...["tidy_windows", "close_window", "list_windows", "new_window", "create_tab", "reload_extension"]
      .map(type => ({ agent: "A", type })),
    ...["Target.activateTarget", "Network.getResponseBody", "Browser.close", "Runtime.evaluate"]
      .map(method => ({ ...tabA, type: "cdp", method })),
  ];
  for (const op of ops) {
    const r = await f.dispatchPolled(poll(op), ack);
    expect(r).toMatchObject({ ...lease, ok: false });
  }
  expect(f.lookups).toEqual([]);
  expect(f.calls).toEqual([]);
});

test("scoped tab list and status return no other sessions or pooled diagnostics", async () => {
  const f = await fixture([[1, "A"], [2, "B"], [3, "recovered"]]);
  f.ids.add(99);
  const listed = await f.dispatchPolled(poll({ type: "list_tabs", agent: "A" }), ack);
  expect(listed.result).toHaveLength(1);
  expect(listed.result[0]).toMatchObject({ tabId: 1, ours: true, ownerVerified: true });
  const status = await f.dispatchPolled(poll({ type: "status", agent: "A" }), ack);
  expect(Object.keys(status.result).sort()).toEqual(["build", "profileLabel", "scopedBrowserCommands", "scopedProtocol", "workerId"]);
  expect(status.result.scopedProtocol).toBe(protocol);
  expect(f.current()).toBe(3);
});

test("scoped claim requires a managed window, retains another caller's shell and confirms ownership", async () => {
  const f = await fixture();
  const claim = poll({ type: "claim", agent: "A", windowId: 7, url: "about:blank", active: false });
  f.ids.add(99);
  expect((await f.dispatchPolled(claim, ack)).ok).toBe(false);
  expect(f.calls).toEqual([]);
  f.ids.delete(99);
  f.urls.set(2, "chrome-extension://fixture/shell.html");
  const result = await f.dispatchPolled(claim, ack);
  expect(result).toMatchObject({ ...lease, ok: true, result: {
    tabId: 100, windowId: 7, ours: true, ownerVerified: true,
  } });
  expect(f.ids.has(2)).toBe(true);
  expect(f.owners.get(2)).toBe("B");
  expect(f.owners.get(100)).toBe("A");
  expect(f.calls.slice(0, 2)).toEqual(["create:7", "attach:100"]);
});

test("scoped auto-attach and CDP actions cannot follow a changed selection", async () => {
  const f = await fixture();
  f.attached.delete(1);
  f.hooks.afterSend = () => f.select(2);
  const result = await f.dispatchPolled(poll({ ...tabA, type: "eval", expression: "1" }), ack);
  expect(result).toEqual({ ...lease, ok: true, result: { value: 1 } });
  const snap = await f.dispatchPolled(poll({ ...tabA, type: "snapshot" }), ack);
  expect(snap.result.elements).toEqual([]);
  const cdp = await f.dispatchPolled(poll({ ...tabA, type: "cdp", method: "Page.reload", params: {} }), ack);
  expect(cdp.result.result.target).toBe(1);
  expect(f.calls.every((entry: string) => entry.endsWith(":1"))).toBe(true);
  expect(f.current()).toBe(2);
});

// A shared worker state, two independently acknowledged sessions. These overlap
// at the real dispatcher boundary, not two unrelated copies of the ownership maps.
test("overlapping A/B actions keep distinct tabs and B finishes after A exits", async () => {
  const A = "aaaaaaaaaaaa", B = "bbbbbbbbbbbb";
  const f = await fixture([[1, A]]);
  // Model the initial owned shell in a managed window, before either client claims.
  f.urls.set(1, "chrome-extension://fixture/shell.html");
  f.attached.clear();
  f.lastTabFor.clear();
  f.select(null);
  let sequence = 0;
  async function request(agent: string, type: string, fields: Record<string, unknown> = {}) {
    const idx = ++sequence;
    const receipt = { id: idx.toString(16).padStart(12, "0"), lease: idx, scopedProtocol: protocol };
    const wire = { type: protocol, id: receipt.id, lease: idx, command: { agent, type, ...fields } };
    const reply = await f.dispatchPolled(wire, async (path: string, body: unknown) => {
      expect(path).toBe("/ack");
      expect(body).toEqual(receipt);
      return { status: 200, json: async () => ({ ...receipt, ok: true }) };
    });
    expect(reply).toMatchObject({ ...receipt, ok: true });
    return reply.result;
  }
  async function open(agent: string) {
    const { windowId } = await request(agent, "ensure_window");
    const url = "https://example.invalid/" + agent;
    const claim = await request(agent, "claim", { windowId, active: false, url });
    expect(claim).toMatchObject({ windowId, ours: true, ownerVerified: true });
    return { tabId: claim.tabId, windowId, target: { tabId: claim.tabId, requireOwner: true } };
  }
  const a = await open(A);
  const b = await open(B);
  expect(a.tabId).not.toBe(b.tabId);
  // Per-agent lease (15 Dec 2026): B does not land in A's window, and every
  // window either helper caused to be made was made unfocused.
  expect(a.windowId).not.toBe(b.windowId);
  expect(f.createdWindows).toHaveLength(2);
  expect(f.createdWindows.every((o: any) => o.focused === false)).toBe(true);
  expect(f.createdWindows.every((o: any) => o.state === 'minimized' && o.width == null)).toBe(true);
  async function view(agent: string) {
    const tabs = await request(agent, "list_tabs");
    return tabs.map((t: { tabId: number; url: string }) => [t.tabId, t.url]);
  }
  const bOnly = [[b.tabId, "https://example.invalid/" + B]];
  expect(await Promise.all([view(A), view(B)])).toEqual([[[a.tabId, "https://example.invalid/" + A]], bOnly]);
  let started!: () => void, finish!: () => void;
  const waiting = new Promise<void>(resolve => { started = resolve; });
  const blocked = new Promise<void>(resolve => { finish = resolve; });
  f.hooks.beforeEvalReply = async (tabId: number) => {
    if (tabId === b.tabId) { started(); await blocked; }
  };
  const pending = request(B, "eval", { ...b.target, expression: "1" });
  try {
    expect(await Promise.race([waiting.then(() => "waiting"), pending.then(() => "early")])).toBe("waiting");
    expect(await request(A, "eval", { ...a.target, expression: "1" })).toEqual({ value: a.tabId });
    // A's leased window holds only A's tab at release, so it goes with it;
    // B's window and tab are untouched.
    expect(await request(A, "release", { windowId: a.windowId })).toMatchObject({
      closed: [a.tabId], detached: [a.tabId], failedToClose: [], failedToDetach: [], windowRemoved: true,
    });
    expect(f.attached.has(b.tabId)).toBe(true);
    expect(f.owners.get(b.tabId)).toBe(B);
    expect(f.lastTabFor.get(B)).toBe(b.tabId);
    expect(f.calls).not.toContain("detach:" + b.tabId);
    expect(f.calls).not.toContain("window:" + b.windowId);
    expect(f.calls.filter((name: string) => name.startsWith("Runtime.evaluate:"))).toEqual([
      "Runtime.evaluate:" + b.tabId, "Runtime.evaluate:" + a.tabId,
    ]);
  } finally {
    finish();
  }
  expect(await pending).toEqual({ value: b.tabId });
  expect(await Promise.all([view(A), view(B)])).toEqual([[], bOnly]);
  expect((await request(B, "snapshot", b.target)).elements).toEqual([]);
  expect(f.calls.at(-1)).toBe("Accessibility.getFullAXTree:" + b.tabId);
});

async function imageFixture() {
  const f = await fixture();
  f.responses.set("Accessibility.getFullAXTree", { nodes: [23, 24].map(backendDOMNodeId => ({
    backendDOMNodeId, role: { value: "button" }, name: { value: "Example" },
  })) });
  f.responses.set("Page.getLayoutMetrics", {
    cssLayoutViewport: { pageX: 10, pageY: 70, clientWidth: 768, clientHeight: 512 },
    cssContentSize: { x: 0, y: 0, width: 900, height: 1800 },
  });
  f.responses.set("DOM.getBoxModel", { model: { border: [12, 8, 112, 8, 112, 38, 12, 38] } });
  f.responses.set("Page.captureScreenshot", { data: "AQID" });
  f.responses.set("DOM.resolveNode", { object: { objectId: "node-23" } });
  f.responses.set("Runtime.callFunctionOn", { result: { value: 1 } });
  let sequence = 1000;
  async function dispatch(type: string, fields: Record<string, unknown> = {}) {
    const n = ++sequence;
    const receipt = { lease: n, id: n.toString(16).padStart(12, "0"), scopedProtocol: protocol };
    const wire = { ...poll({ ...tabA, type, ...fields }), lease: n, id: receipt.id };
    const r = await f.dispatchPolled(wire, async () => ({
      status: 200, json: async () => ({ ...receipt, ok: true }),
    }));
    expect(r).toMatchObject(receipt);
    return r;
  }
  const snap = await dispatch("snapshot", { max: 1 });
  expect(snap.result).toMatchObject({ tabId: 1, ownerVerified: true, snapshotId: snap.id,
    shown: 1, elements: [{ ref: "e23", name: "Example", role: "button" }] });
  return { ...f, dispatch, uid: { snapshotId: snap.id, backendNodeId: 23 } };
}

test("typed captures keep viewport, full-page and exact UID clips distinct on the named tab", async () => {
  const f = await imageFixture();
  f.hooks.afterSend = () => f.select(2);
  const view = await f.dispatch("screenshot", { format: "png", fullPage: false });
  expect(view.result).toEqual({ tabId: 1, ownerVerified: true, format: "png", base64: "AQID" });
  const full = await f.dispatch("screenshot", { format: "jpeg", quality: 0, fullPage: true });
  expect(full.result.format).toBe("jpeg");
  const clip = await f.dispatch("screenshot", { format: "webp", ...f.uid });
  expect(clip.result).toEqual({ tabId: 1, ownerVerified: true, format: "webp", base64: "AQID", ...f.uid });
  expect(f.debuggerCalls.filter((c: any) => c.method === "Page.captureScreenshot")
    .map((c: any) => c.params)).toEqual([
    { format: "png" },
    { format: "jpeg", quality: 0, captureBeyondViewport: true,
      clip: { x: 0, y: 0, width: 900, height: 1800, scale: 1 } },
    { format: "webp", captureBeyondViewport: true,
      clip: { x: 22, y: 78, width: 100, height: 30, scale: 1 } },
  ]);
  expect(f.calls.every((line: string) => line.endsWith(":1"))).toBe(true);
});

test("capture rejects malformed options, absent geometry and oversize responses without wider fallback", async () => {
  const f = await imageFixture();
  for (const options of [{ format: "gif" }, { format: "png", quality: 1 }, { format: "webp", quality: -1 },
    { format: "jpeg", quality: 101 }, { ...f.uid, format: "png", fullPage: true },
    { format: "png", clip: { width: 5 } }, { format: "png", backendNodeId: 23 }]) {
    expect((await f.dispatch("screenshot", options)).ok).toBe(false);
  }
  f.responses.set("DOM.getBoxModel", { model: {} });
  expect((await f.dispatch("screenshot", { ...f.uid, format: "png" })).ok).toBe(false);
  f.responses.set("Page.getLayoutMetrics", { cssContentSize: { x: 0, y: 0, width: 4096, height: 4097 } });
  expect((await f.dispatch("screenshot", { format: "png", fullPage: true })).ok).toBe(false);
  expect(f.calls).not.toContain("Page.captureScreenshot:1");
  f.responses.set("Page.getLayoutMetrics", { cssLayoutViewport: { clientWidth: 1, clientHeight: 1 } });
  f.responses.set("Page.captureScreenshot", { data: "A".repeat(4 * 1024 * 1024) });
  const tooBig = await f.dispatch("screenshot", { format: "png" });
  expect(tooBig.ok).toBe(false);
  expect(tooBig.error).toContain("bridge limit");
  expect(tooBig.result).toBeUndefined();
});

test("UIDs are shown-snapshot, owner and tab specific, and expire on replacement or navigation", async () => {
  const f = await imageFixture();
  for (const fields of [{ ...f.uid, backendNodeId: 24 }, { ...f.uid, tabId: 2, agent: "B" },
    { ...f.uid, agent: "B" }, { ...f.uid, snapshotId: "00000000ffff" }]) {
    expect((await f.dispatch("uid_click", fields)).ok).toBe(false);
    expect((await f.dispatch("screenshot", { ...fields, format: "png" })).ok).toBe(false);
  }
  expect((await f.dispatch("uid_click", { ...f.uid, selector: "button" })).ok).toBe(false);
  const replacement = await f.dispatch("snapshot");
  expect((await f.dispatch("uid_click", f.uid)).ok).toBe(false);
  await f.dispatch("navigate", { url: "https://example.invalid/next" });
  expect((await f.dispatch("uid_click", { ...f.uid, snapshotId: replacement.id })).ok).toBe(false);
  expect(f.calls).not.toContain("DOM.resolveNode:1");
  expect(f.calls).not.toContain("Page.captureScreenshot:1");
  expect((await f.run({ type: "snapshot", tabId: 1 })).snapshotId).toBeUndefined();
});

test("fixed UID click is bound to its node and consumes the snapshot even on partial failure", async () => {
  for (const [want, actual] of [[1, 1], [2, 2], [2, 1], [1, 0]]) {
    const f = await imageFixture();
    f.hooks.afterSend = () => f.select(2);
    f.responses.set("Runtime.callFunctionOn", { result: { value: actual } });
    const result = await f.dispatch("uid_click", { ...f.uid, dblClick: want === 2 });
    expect(result.ok).toBe(want === actual);
    if (result.ok) expect(result.result).toEqual({
      ...f.uid, clicked: true, clicks: want, tabId: 1, ownerVerified: true,
    });
    expect((await f.dispatch("uid_click", f.uid)).ok).toBe(false);
    expect(f.calls.slice(1)).toEqual(["DOM.resolveNode:1", "Runtime.callFunctionOn:1", "Runtime.releaseObject:1"]);
    expect(f.debuggerCalls[1].params).toEqual({ backendNodeId: 23 });
    expect(f.debuggerCalls[2].params).toMatchObject({ objectId: "node-23", arguments: [{ value: want }] });
  }
});

test("owner loss during resolve or measurement precludes any follow-on click or capture", async () => {
  for (const type of ["uid_click", "screenshot"]) {
    const f = await imageFixture();
    f.hooks.afterSend = () => f.owners.set(1, "B");
    const r = await f.dispatch(type, type === "screenshot" ? { ...f.uid, format: "png" } : f.uid);
    expect(r.ok).toBe(false);
    expect(f.calls).not.toContain("Runtime.callFunctionOn:1");
    expect(f.calls).not.toContain("Page.captureScreenshot:1");
  }
});

test("typed hover dispatches one move on an exact hit and never falls back to drag or focus", async () => {
  const f = await imageFixture();
  f.hooks.afterSend = () => f.select(2);
  f.responses.set("DOM.getNodeForLocation", { backendNodeId: 24 });
  expect((await f.dispatch("uid_hover", f.uid)).ok).toBe(false);
  expect((await f.dispatch("uid_drag", f.uid)).ok).toBe(false);
  expect(f.calls).not.toContain("Input.dispatchMouseEvent:1");
  f.responses.set("DOM.getNodeForLocation", { backendNodeId: 23 });
  const hover = await f.dispatch("uid_hover", f.uid);
  expect(hover.result).toEqual({ ...f.uid, tabId: 1, hovered: true, ownerVerified: true });
  expect((await f.dispatch("uid_hover", f.uid)).ok).toBe(false);
  expect(f.debuggerCalls.filter((c: any) => c.method === "Input.dispatchMouseEvent")).toEqual([{
    tabId: 1, method: "Input.dispatchMouseEvent", params: { type: "mouseMoved", x: 62, y: 23, buttons: 0 },
  }]);
  expect(f.calls.every((line: string) => line.endsWith(":1"))).toBe(true);
});

test("typed form fill binds every field to one tab, resolves in order and consumes the snapshot", async () => {
  const f = await imageFixture();
  f.hooks.afterSend = () => f.select(2);
  const snapshotId = (await f.dispatch("snapshot")).id;
  const fields = [{ backendNodeId: 23, value: "Alpha" }, { backendNodeId: 24, value: "Bravo" }];
  f.responses.set("DOM.resolveNode", ({backendNodeId}: { backendNodeId: number }) =>
    ({ object: { objectId: "node-" + backendNodeId } }));
  f.responses.set("Runtime.callFunctionOn", { result: { value: fields.length } });
  const result = await f.dispatch("uid_fill", { snapshotId, fields });
  expect(result.result).toEqual({ tabId: 1, snapshotId, ownerVerified: true, filled: [23, 24] });
  expect((await f.dispatch("uid_fill", { snapshotId, fields })).ok).toBe(false);
  expect(f.calls.slice(2)).toEqual(["DOM.resolveNode:1", "DOM.resolveNode:1", "Runtime.callFunctionOn:1",
    "Runtime.releaseObject:1", "Runtime.releaseObject:1"]);
  expect(f.debuggerCalls[4].params).toMatchObject({
    objectId: "node-23", arguments: [{ objectId: "node-24" }, { value: ["Alpha", "Bravo"] }],
  });
});

test("typed fill refuses wrong owners, hidden UIDs, malformed or oversized fields and redacts failures", async () => {
  const f = await imageFixture();
  const field = { backendNodeId: 23, value: "fixture-marker" };
  const snapshotId = f.uid.snapshotId;
  for (const bad of [
    { fields: [] }, { fields: [field, field] }, { fields: [{ ...field, backendNodeId: 24 }] },
    { fields: [field], agent: "B" }, { fields: [{ ...field, force: true }] },
    { fields: [{ ...field, value: "é".repeat(2049) }] },
    { fields: Array.from({ length: 9 }, (_, i) => ({ backendNodeId: i + 1, value: "a".repeat(4096) })) },
    { fields: Array.from({ length: 33 }, (_, i) => ({ backendNodeId: i + 1, value: "a" })) },
  ]) {
    const rejected = await f.dispatch("uid_fill", { snapshotId, ...bad });
    expect(rejected.ok).toBe(false);
    expect(JSON.stringify(rejected)).not.toContain(field.value);
  }
  expect(f.calls).not.toContain("DOM.resolveNode:1");
  f.responses.set("Runtime.callFunctionOn", () => { throw new Error(field.value); });
  const rejected = await f.dispatch("uid_fill", { snapshotId, fields: [field] });
  expect(rejected.ok).toBe(false);
  expect(rejected.error).toContain("inspect the form");
  expect(JSON.stringify(rejected)).not.toContain(field.value);
  expect(f.calls.at(-1)).toBe("Runtime.releaseObject:1");
  expect((await f.dispatch("uid_fill", { snapshotId, fields: [field] })).ok).toBe(false);
});

test("fixed setter preflights every field and refuses credential, payment and ambiguous numeric controls", async () => {
  const f = await imageFixture();
  const result = await f.dispatch("uid_fill", { snapshotId: f.uid.snapshotId,
    fields: [{ backendNodeId: 23, value: "Alpha" }] });
  expect(result.result.filled).toEqual([23]);
  const setter = f.debuggerCalls.find((c: any) => c.method === "Runtime.callFunctionOn").params.functionDeclaration;
  // Exercise the shipped fixed function, not a second copy of its input policy.
  class Input {
    type = "text"; name = "note"; isConnected = true; readOnly = false;
    maxLength = -1; autocomplete = "off"; text = ""; events = 0;
    get value() { return this.text; }
    set value(v: string) { this.text = v; }
    getAttribute(k: string) { return k === "autocomplete" ? this.autocomplete : null; }
    getClientRects() { return [1]; }
    closest() { return null; }
    matches() { return false; }
    dispatchEvent() { this.events++; }
  }
  function populate(a: Input, b: Input, value = "Bravo") {
    return runInNewContext("(" + setter + ").call(a, b, ['Alpha', value])", {
      HTMLInputElement: Input, HTMLTextAreaElement: class {}, Event: class {}, a, b, value,
    });
  }
  for (const refusal of [{ type: "password" }, { type: "file" }, { name: "cardNumber" }, { name: "otp" },
    { autocomplete: "one-time-code" }, { readOnly: true }, { isConnected: false }, { name: "apiKey" }]) {
    const a = new Input(), b = Object.assign(new Input(), refusal);
    expect(populate(a, b)).toBe(0);
    expect([a.text, b.text, a.events, b.events]).toEqual(["", "", 0, 0]);
  }
  const a = new Input(), b = new Input();
  expect(populate(a, b, "123456")).toBe(0);
  expect(populate(a, b)).toBe(2);
  expect([a.text, b.text, a.events, b.events]).toEqual(["Alpha", "Bravo", 2, 2]);
});
