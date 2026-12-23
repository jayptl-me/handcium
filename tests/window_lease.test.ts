// A session's window is a lease, not a home (3 Dec 2026).
//
// Dia answers the closing of a window's last tab by putting its own start page in that window
// - a NEW tab id - instead of closing the window. So a session that claimed a tab, did its
// work and closed the tab left behind a window that was no longer "all ours": the tidy sweep
// refused it and the orphan sweep could not prove it (25 such windows on the user's Mac, 3 Dec).
// The fix is at the source: `claim` hands the caller the window id, and `release` gives the
// window back when nothing of the user's is in it.
//
// The fake browser below copies the one behaviour that caused the leak: closing a window's
// last tab parks a new start-page tab in it. No browser is touched.
//
// Run with: bun test tests/window_lease.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import {
  AGENT_WINDOW_CAP,
  isClaimedWindow,
  loadClaimedWindows,
  planAgentWindow,
  planWindowReuse,
  releaseDecision,
  releaseWindow,
} from "../extension/window-lease.js";
import { tabsForRelease } from "../extension/owners.js";

const OUR_ORIGIN = "chrome-extension://abcdefghijklmnop/";
const START_PAGE = "chrome://start-page/7FA3C0C5-2023-4E0F";

// `park` says what URL the tab Dia parks in a window reports, read by read. The default is
// the live end state (a start page); the list form copies the race itself - a tab that has no
// URL yet on the first read and the start page a moment later.
function fakeBrowser(opts: { park?: string[] } = {}) {
  const wins = new Map<number, Array<{ id: number; url: string }>>();
  const removed: number[] = [];
  const plans = new Map<number, string[]>();   // tabId -> what to report, read by read
  const reads = { windowsGet: 0 };
  const state = { nextWindow: 1, nextTab: 1 };
  const api = {
    windows: {
      create: async () => {
        const id = state.nextWindow++;
        wins.set(id, []);
        return { id, tabs: [] };
      },
      get: async (id: number) => {
        reads.windowsGet++;
        const tabs = wins.get(id);
        if (!tabs) throw new Error("No window with id: " + id);
        return {
          id,
          tabs: tabs.map((t) => {
            const plan = plans.get(t.id);
            if (!plan || !plan.length) return { ...t };
            const url = plan[0];
            if (plan.length > 1) plan.shift();
            return { ...t, url };
          }),
        };
      },
      remove: async (id: number) => {
        if (!wins.has(id)) throw new Error("No window with id: " + id);
        wins.delete(id);
        removed.push(id);
      },
    },
    tabs: {
      create: async ({ windowId, url }: { windowId: number; url: string }) => {
        const tab = { id: state.nextTab++, url };
        const tabs = wins.get(windowId);
        if (!tabs) throw new Error("No window with id: " + windowId);
        tabs.push(tab);
        return { ...tab, windowId };
      },
      remove: async (id: number) => {
        for (const tabs of wins.values()) {
          const i = tabs.findIndex((t) => t.id === id);
          if (i < 0) continue;
          tabs.splice(i, 1);
          // Dia's own answer to a closed last tab: a start page, a new id, same window.
          if (tabs.length === 0) {
            const parkId = state.nextTab++;
            if (opts.park) plans.set(parkId, [...opts.park]);
            tabs.push({ id: parkId, url: opts.park ? opts.park[0] : START_PAGE });
          }
          return;
        }
        throw new Error("No tab with id: " + id);
      },
    },
  };
  return { api, wins, removed, reads };
}

// What `release` does in background.js followed by the lease step. `agent` and `owners` are the
// P1/P6 change: a caller closes its own tabs, and the window only goes when nothing else is in it.
async function release(
  b: ReturnType<typeof fakeBrowser>,
  windowId: number,
  ownedTabs: Set<number>,
  ownedWindows: Set<number>,
  owners: Map<number, string> = new Map(),
  agent?: string,
) {
  for (const id of tabsForRelease(ownedTabs, owners, agent)) {
    try { await b.api.tabs.remove(id); } catch (e) {}
    ownedTabs.delete(id);
    owners.delete(id);
  }
  return releaseWindow(b.api, windowId, { ownedTabs, ownedWindows, owners, ourOrigin: OUR_ORIGIN, agent });
}

test("claim, work, release: the window Dia parked a start page in is given back", async () => {
  const b = fakeBrowser();
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();

  // ensure_window: one window of ours, born on our shell page.
  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const tab = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(tab.id);

  // The session navigates its tab, then lets it go. Dia parks a start page in the window.
  const lease = await release(b, win.id, ownedTabs, ownedWindows);

  expect(lease.windowRemoved).toBe(true);
  expect(b.removed).toEqual([win.id]);     // exactly one windows.remove, for that window
  expect(b.wins.size).toBe(0);             // and no window left behind
  expect(ownedWindows.size).toBe(0);
  expect(ownedTabs.size).toBe(0);
});

test("another agent's page keeps the window open, even when it looks like a shell", async () => {
  // P6 (4 Dec 2026). P5 put every page hand in ONE window, so the union is no longer enough to
  // decide "only ours is in here": agent B claims a tab and has not navigated yet, so its tab
  // shows our own shell.html - indistinguishable from a shell by URL alone. Agent A's release
  // used to close the window (a shell page is skippable whoever owns it) and take B's page with
  // it. The same window with the same tabs, released by no agent at all, still goes: that is the
  // legacy path, and it is what proves the guard is the named caller and not the URL.
  const b = fakeBrowser();
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const owners = new Map<number, string>();

  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const mine = await b.api.tabs.create({ windowId: win.id, url: "https://chatgpt.com/c/mine" });
  ownedTabs.add(mine.id); owners.set(mine.id, "agent-a");
  const theirs = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(theirs.id); owners.set(theirs.id, "agent-b");

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "agent-a");

  expect(lease.windowRemoved).toBe(false);
  expect(lease.keptTabs).toEqual([theirs.id]);
  expect(String(lease.why)).toContain("not ours");
  expect(b.removed).toEqual([]);                 // the window was not closed
  expect(b.wins.has(win.id)).toBe(true);
  expect(ownedTabs.has(theirs.id)).toBe(true);   // B's page survived
  expect(ownedTabs.has(mine.id)).toBe(false);    // A's own page did go
  expect(owners.get(theirs.id)).toBe("agent-b");

  // An agentless caller fails closed too: it must refuse to remove a window holding a live agent's tab.
  const anon = await release(b, win.id, ownedTabs, ownedWindows, owners);
  expect(anon.windowRemoved).toBe(false);
  expect(anon.keptTabs).toEqual([theirs.id]);
  expect(b.removed).toEqual([]);
  expect(b.wins.has(win.id)).toBe(true);
  expect(ownedWindows.has(win.id)).toBe(true);
  expect(ownedTabs.has(theirs.id)).toBe(true);
});

test("a window holding even one tab of the user's is refused, never emptied", async () => {
  const b = fakeBrowser();
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const owners = new Map<number, string>();
  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const ours = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(ours.id); owners.set(ours.id, "agent-a");
  const his = await b.api.tabs.create({ windowId: win.id, url: "https://example.com/notes" });

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "agent-a");

  expect(lease.windowRemoved).toBe(false);
  expect(b.removed).toEqual([]);           // the window is still there
  expect(b.wins.has(win.id)).toBe(true);
  expect(b.wins.get(win.id)!.map((t) => t.id)).toEqual([his.id]);
  expect(String(lease.why)).toContain("not ours");
});

test("a parked tab that has not got a URL yet is waited for, then the window is given back", async () => {
  // The live race (3 Dec 2026): `release` closed our tab, Dia parked the start page in that
  // instant, the first read saw a tab with no URL, the decision refused, and the window was
  // left on screen holding it. Same reply as the leak: "1 tab(s) that are not ours".
  const b = fakeBrowser({ park: ["about:blank", START_PAGE] });
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const owners = new Map<number, string>();
  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const tab = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(tab.id); owners.set(tab.id, "agent-a");

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "agent-a");

  // The broken reply, word for word, is {"windowRemoved":false,"keptTabs":[…],
  // "why":"that window holds 1 tab(s) that are not ours"}. This line fails with it.
  expect(JSON.stringify(lease)).not.toContain("not ours");
  expect(lease.windowRemoved).toBe(true);
  expect(b.removed).toEqual([win.id]);
  expect(b.wins.size).toBe(0);
  expect(ownedWindows.size).toBe(0);
  expect(b.reads.windowsGet).toBeGreaterThan(1);   // it waited and re-read
});

test("a parked tab already showing a real page is refused on the first read, no waiting", async () => {
  // The asymmetry that keeps the guard strict: only a tab with no URL yet may be waited for.
  // A tab with any real URL refuses immediately, so the delay cannot walk a page of the user's out
  // of the decision.
  const b = fakeBrowser({ park: ["https://example.com/"] });
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const owners = new Map<number, string>();
  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const tab = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(tab.id); owners.set(tab.id, "agent-a");

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "agent-a");

  expect(lease.windowRemoved).toBe(false);
  expect(b.removed).toEqual([]);           // windows.remove was never called
  expect(b.reads.windowsGet).toBe(1);      // one read: no retry, no delay
  expect(b.wins.has(win.id)).toBe(true);
  expect(String(lease.why)).toContain("not ours");
  // The loan is over anyway: a refused window must stop being claimed, or the orphan sweep
  // (`tidy_windows`, which skips anything still in ownedWindows) can never see it.
  expect(ownedWindows.has(win.id)).toBe(false);
});

test("a parked tab that never gets a URL is refused at the deadline, and still dropped", async () => {
  const b = fakeBrowser({ park: ["about:blank"] });
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const owners = new Map<number, string>();
  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const tab = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(tab.id); owners.set(tab.id, "agent-a");

  const started = Date.now();
  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "agent-a");

  expect(lease.windowRemoved).toBe(false);
  expect(b.removed).toEqual([]);
  expect(b.wins.has(win.id)).toBe(true);
  expect(String(lease.why)).toContain("not ours");
  expect(ownedWindows.has(win.id)).toBe(false);
  expect(Date.now() - started).toBeGreaterThanOrEqual(1400);   // waited out the full deadline
  expect(b.reads.windowsGet).toBeGreaterThanOrEqual(6);
});

test("a window that is already gone is reported, not thrown", async () => {
  const b = fakeBrowser();
  const lease = await releaseWindow(b.api, 404, { ownedTabs: new Set(), ownedWindows: new Set(), owners: new Map(), ourOrigin: OUR_ORIGIN });
  expect(lease.windowRemoved).toBe(false);
  expect(b.removed).toEqual([]);
});

// P7, 4 Dec 2026: since P5 one window serves every agent, so "refused" has two causes that need
// opposite answers. A refused release used to drop the claim on every path, which was right when
// one session owned the window and wrong the moment a second one is still in it - measured live:
// after a refused release the shared window was no longer ours and the next `ensure_window` made
// a NEW one. That is the 32-window pile returning by a path P5 did not consider.
test("a refused release keeps the claim while another agent is still in the window", async () => {
  const b = fakeBrowser();
  const win = await b.api.windows.create();
  const ownedWindows = new Set<number>([win.id]);

  const alphaTab = await b.api.tabs.create({ windowId: win.id, url: "https://example.com/alpha" });
  const betaTab = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  const ownedTabs = new Set([alphaTab.id, betaTab.id]);
  const owners = new Map([[alphaTab.id, "alpha"], [betaTab.id, "beta"]]);

  // alpha gives its own tab up; beta's tab is claimed and sitting on our shell page, exactly
  // the state P6 protects.
  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "alpha");

  expect(lease.windowRemoved).toBe(false);
  expect(b.wins.has(win.id)).toBe(true);
  // THE FIX: the window is still somebody's workplace, so it is still claimed.
  expect(ownedWindows.has(win.id)).toBe(true);
  expect(lease.sharedWith).toEqual([betaTab.id]);
  // and the refusal is still a refusal - nothing of beta's was closed
  expect(b.wins.get(win.id)!.map((t) => t.id)).toEqual([betaTab.id]);
});

// 5 Dec 2026, worker-start adoption (fix round 2, finding 3): after a restart every restored tab
// carries an owner, a shell.html placeholder included. `isShellYours` must still treat a
// `recovered` shell as NOT this caller's shell to close (P6: in another worker a live agent may
// have claimed it and not navigated yet), so the window is refused. But a recovered owner is not
// a live sharer, so the claim MUST be dropped - otherwise `sharedWith` keeps the claim, the
// orphan sweep skips the window, and the 25-shell leak returns invisible to both sweeps.
test("a recovered shell is still refused, and the claim is dropped so the sweep can see it", async () => {
  const b = fakeBrowser();
  const win = await b.api.windows.create();
  const ownedWindows = new Set<number>([win.id]);

  const shell = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  const ownedTabs = new Set([shell.id]);
  const owners = new Map([[shell.id, "recovered"]]);   // what adoption leaves behind

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "alpha");

  expect(lease.windowRemoved).toBe(false);
  expect(lease.keptTabs).toEqual([shell.id]);          // P6: never closed as a shell
  expect(lease.sharedWith).toBeUndefined();            // a recovered owner is not a live sharer
  expect(ownedWindows.has(win.id)).toBe(false);        // the claim is gone
  expect(b.wins.has(win.id)).toBe(true);               // and nothing was closed
});

test("and the last agent out still gives the window back", async () => {
  const b = fakeBrowser();
  const win = await b.api.windows.create();
  const ownedWindows = new Set<number>([win.id]);

  const betaTab = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  const ownedTabs = new Set([betaTab.id]);
  const owners = new Map([[betaTab.id, "beta"]]);

  // Only beta is left: closing its tab parks a start page, and the window goes as before.
  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "beta");

  expect(lease.windowRemoved).toBe(true);
  expect(b.removed).toEqual([win.id]);
  expect(ownedWindows.has(win.id)).toBe(false);
});

test("a window holding only the user's page is still given up, claimed or not", async () => {
  // The 3 Dec rule has to survive P7: a claim left on a window we refused to close is how the
  // 25-shell leak hid from the sweep. the user's page is not another agent's workplace.
  const b = fakeBrowser();
  const win = await b.api.windows.create();
  const ownedWindows = new Set<number>([win.id]);

  const ours = await b.api.tabs.create({ windowId: win.id, url: "https://example.com/ours" });
  const his = await b.api.tabs.create({ windowId: win.id, url: "https://video.example/" });
  const ownedTabs = new Set([ours.id]);
  const owners = new Map([[ours.id, "alpha"]]);

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners, "alpha");

  expect(lease.windowRemoved).toBe(false);
  expect(lease.keptTabs).toEqual([his.id]);
  expect(lease.sharedWith).toBeUndefined();
  expect(ownedWindows.has(win.id)).toBe(false);
});

test("with no agent named, a window holding a live agent's tab is refused and keeps its claim", async () => {
  const b = fakeBrowser();
  const win = await b.api.windows.create();
  const ownedWindows = new Set<number>([win.id]);

  const ours = await b.api.tabs.create({ windowId: win.id, url: "https://example.com/ours" });
  const his = await b.api.tabs.create({ windowId: win.id, url: "https://video.example/" });
  const ownedTabs = new Set([ours.id]);
  const owners = new Map([[ours.id, "somebody"]]);

  const lease = await release(b, win.id, ownedTabs, ownedWindows, owners);

  // No caller named: fail closed, so neither tab is ours, the live agent's tab is not closed,
  // and the shared window claim is preserved while "somebody" is still using it.
  expect(lease.windowRemoved).toBe(false);
  expect(lease.keptTabs).toEqual([ours.id, his.id]);
  expect(lease.sharedWith).toEqual([ours.id]);
  expect(ownedWindows.has(win.id)).toBe(true);
});

test("with no agent named, an empty window holding only an unowned shell can still be removed", async () => {
  const b = fakeBrowser();
  const win = await b.api.windows.create();
  const ownedWindows = new Set<number>([win.id]);
  const shell = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  const ownedTabs = new Set([shell.id]);
  const owners = new Map<number, string>();

  const lease = await releaseWindow(b.api, win.id, { ownedTabs, ownedWindows, owners, ourOrigin: OUR_ORIGIN, agent: "" });
  expect(lease.windowRemoved).toBe(true);
  expect(b.removed).toEqual([win.id]);
});

test("the claim, as a table: a window holding none of our tabs is not ours", () => {
  const t = (id: number) => ({ id });
  const ours = new Set([2]);
  const isOurs = (id: number) => ours.has(id);

  // The live defect, 3 Dec 2026: window 489959722, four tabs, every one of them the user's.
  expect(isClaimedWindow([t(10), t(11), t(12), t(13)], isOurs)).toBe(false);

  // One of ours among three of his is still a claim: our tab is in that window.
  expect(isClaimedWindow([t(10), t(2), t(12)], isOurs)).toBe(true);

  // Empty, and a window whose tab list could not be read, hold no claim either.
  expect(isClaimedWindow([], isOurs)).toBe(false);
  expect(isClaimedWindow(undefined as any, isOurs)).toBe(false);
});

test("the load path asks the predicate, not the browser alone", () => {
  // Reverting the load path to "the browser still has this window, so it is ours" must fail
  // here: that is the line that put window 489959722 in `ownedWindows` with four of the user's tabs.
  const src = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");
  expect(src).toContain("loadClaimedWindows(chrome, (v && v.ownedWindows) || [],");
  expect(src).not.toMatch(/if \(win\) ownedWindows\.add\(id\);|if \(win\)\s*ownedWindows\.add\(id\)/);
});

test("at load a stranger's window is dropped, and a window holding our tab stays", async () => {
  const b = fakeBrowser();

  // A live lease: our shell tab in the window `claim` handed out.
  const leased = await b.api.windows.create();
  const oursTab = await b.api.tabs.create({ windowId: leased.id, url: OUR_ORIGIN + "shell.html" });
  const ownedTabs = new Set([oursTab.id]);

  // the user's window: four real pages and no tab of ours (the shape found live).
  const his = await b.api.windows.create();
  for (const url of ["https://video.example/", "https://billing.example/",
                     "https://usage.example/", "https://console.example/"]) {
    await b.api.tabs.create({ windowId: his.id, url });
  }

  const isOurs = (id: number) => ownedTabs.has(id);

  // Only his window stored: the load path keeps nothing, so `ownedWindows` ends empty.
  const dropped = await loadClaimedWindows(b.api, [his.id], isOurs);
  const afterDropped = new Set(dropped);
  expect(dropped).toEqual([]);
  expect(afterDropped.size).toBe(0);

  // Both stored, plus an id the browser no longer has: only the leased window survives.
  const kept = await loadClaimedWindows(b.api, [leased.id, his.id, 999], isOurs);
  const afterKept = new Set(kept);
  expect(kept).toEqual([leased.id]);
  expect(afterKept.size).toBe(1);

  // Dropping a claim forgets a window; it never closes one.
  expect(b.removed).toEqual([]);
  expect(b.wins.size).toBe(2);
});

test("the decision, as a table: ours, our shell, Dia's parked start page - and nothing else", () => {
  const tabIds = new Set([1, 2]);
  const isOurs = (id: number) => tabIds.has(id);
  const t = (id: number, url: string) => ({ id, url });

  // Every tab is ours: the ordinary release.
  expect(releaseDecision([t(1, OUR_ORIGIN + "shell.html")], isOurs, OUR_ORIGIN))
    .toEqual({ remove: true });

  // Empty is the leak itself: a window nothing is left in.
  expect(releaseDecision([], isOurs, OUR_ORIGIN)).toEqual({ remove: true });

  // Dia's parked start page, a new id we never opened, still leaves the window a shell.
  expect(releaseDecision([t(77, START_PAGE)], isOurs, OUR_ORIGIN)).toEqual({ remove: true });

  // A page this extension serves counts as ours even if the id was not remembered.
  expect(releaseDecision([t(78, OUR_ORIGIN + "shell.html")], isOurs, OUR_ORIGIN))
    .toEqual({ remove: true });

  // One tab of the user's and the window stays, with the reason and what was kept.
  const refused = releaseDecision(
    [t(1, OUR_ORIGIN + "shell.html"), t(3, "https://chatgpt.com/c/1")], isOurs, OUR_ORIGIN);
  expect(refused.remove).toBe(false);
  expect(refused.keptTabs).toEqual([3]);
  expect(String(refused.why)).toContain("1 tab");

  // Another extension's page is not ours, and a bare about:blank is not evidence.
  expect(releaseDecision([t(79, "chrome-extension://otherid/page.html")], isOurs, OUR_ORIGIN).remove)
    .toBe(false);
  expect(releaseDecision([t(80, "about:blank")], isOurs, OUR_ORIGIN).remove).toBe(false);
  expect(releaseDecision([t(81, "chrome://newtab/")], isOurs, OUR_ORIGIN).remove).toBe(false);
});

// (5 Dec 2026): a stored window id is a claim only while the window still holds a tab of
// ours. `ensure_window` used to reuse the id on existence alone, so after a session closed its
// last tab and Dia parked a start page in that window, the next caller was handed a window that
// was only the user's - and the stale id blocked `new_window` and hid the shell from the orphan
// sweep. `planWindowReuse` is the load-time rule asked at use time: it keeps, reuses and drops.
test("a window Dia parked its start page in is dropped, not reused", async () => {
  const b = fakeBrowser();
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const ours = (id: number) => ownedTabs.has(id);

  // Our tab, then closed: the fake parks Dia's start page in the same window.
  const win = await b.api.windows.create();
  const tab = await b.api.tabs.create({ windowId: win.id, url: "https://chatgpt.com/c/1" });
  ownedTabs.add(tab.id);
  ownedWindows.add(win.id);
  await b.api.tabs.remove(tab.id);
  ownedTabs.delete(tab.id);

  const plan = await planWindowReuse(b.api, [...ownedWindows], ours);
  expect(plan.reuse).toBe(null);          // the old rule said `reused: true` here
  expect(plan.kept).toEqual([]);
  expect(plan.drop).toEqual([win.id]);    // and the caller is told to forget it
});

test("a window that still holds a tab of ours is reused, in stored order", async () => {
  const b = fakeBrowser();
  const ownedTabs = new Set<number>();
  const ours = (id: number) => ownedTabs.has(id);

  const gone = 99;                        // a stored id whose window no longer exists
  const win = await b.api.windows.create();
  const tab = await b.api.tabs.create({ windowId: win.id, url: "https://chatgpt.com/c/2" });
  ownedTabs.add(tab.id);

  const plan = await planWindowReuse(b.api, [gone, win.id], ours);
  expect(plan.reuse).toBe(win.id);
  expect(plan.kept).toEqual([win.id]);
  expect(plan.drop).toEqual([gone]);      // gone, so a dropped claim rather than a throw
});

// Per-agent window lease (15 Dec 2026): one leased window per helper, cap 2.
// `kept` is planWindowReuse's live set; `windowOwners` is the ephemeral
// windowId -> agent map. A stale lease whose window is not kept neither
// reuses nor counts toward the cap.
test("planAgentWindow: the same agent reuses its own live leased window (duplicate ensure is idempotent)", () => {
  const owners = new Map([[11, "agent-A"], [22, "agent-B"]]);
  const first = planAgentWindow({ kept: [11, 22], windowOwners: owners, agent: "agent-A" });
  const second = planAgentWindow({ kept: [11, 22], windowOwners: owners, agent: "agent-A" });
  expect(first.reuse).toBe(11);
  expect(first.create).toBe(false);
  expect(second.reuse).toBe(11);
});

test("planAgentWindow: a second agent creates its own window while under the cap", () => {
  const owners = new Map([[11, "agent-A"]]);
  const got = planAgentWindow({ kept: [11], windowOwners: owners, agent: "agent-B" });
  expect(got.reuse).toBeNull();
  expect(got.create).toBe(true);
  expect(got.refused).toBeFalsy();
});

test("planAgentWindow: a third helper is refused at cap 2, naming the wait", () => {
  expect(AGENT_WINDOW_CAP).toBe(2);
  const owners = new Map([[11, "agent-A"], [22, "agent-B"]]);
  const got = planAgentWindow({ kept: [11, 22], windowOwners: owners, agent: "agent-C" });
  expect(got.refused).toBe(true);
  expect(got.create).toBe(false);
  expect(got.reason).toContain("capacity (2)");
  expect(got.fix).toContain("release");
});

test("planAgentWindow: a stale lease outside the kept set neither reuses nor counts toward the cap", () => {
  // A's window is gone (not kept): A creates fresh, and the stale entry does
  // not spend a slot that B is using.
  const owners = new Map([[99, "agent-A"], [11, "agent-B"]]);
  const got = planAgentWindow({ kept: [11], windowOwners: owners, agent: "agent-A" });
  expect(got.reuse).toBeNull();
  expect(got.create).toBe(true);
  // C has a stale lease but the two live leases are full: still refused.
  const full = new Map([[99, "agent-C"], [11, "agent-A"], [22, "agent-B"]]);
  expect(planAgentWindow({ kept: [11, 22], windowOwners: full, agent: "agent-C" }).refused).toBe(true);
});
