// A session's window is a lease, not a home (3 Dec 2026, H31).
//
// Dia answers the closing of a window's last tab by putting its own start page in that window
// - a NEW tab id - instead of closing the window. So a session that claimed a tab, did its
// work and closed the tab left behind a window that was no longer "all ours": the tidy sweep
// refused it and the orphan sweep could not prove it (25 such windows on Jay's Mac, 3 Dec).
// The fix is at the source: `claim` hands the caller the window id, and `release` gives the
// window back when nothing of Jay's is in it.
//
// The fake browser below copies the one behaviour that caused the leak: closing a window's
// last tab parks a new start-page tab in it. No browser is touched.
//
// Run with: bun test tests/window_lease.test.ts
import { expect, test } from "bun:test";
import { releaseDecision, releaseWindow } from "../extension/window-lease.js";

const OUR_ORIGIN = "chrome-extension://abcdefghijklmnop/";
const START_PAGE = "chrome://start-page/7FA3C0C5-2023-4E0F";

function fakeBrowser() {
  const wins = new Map<number, Array<{ id: number; url: string }>>();
  const removed: number[] = [];
  const state = { nextWindow: 1, nextTab: 1 };
  const api = {
    windows: {
      create: async () => {
        const id = state.nextWindow++;
        wins.set(id, []);
        return { id, tabs: [] };
      },
      get: async (id: number) => {
        const tabs = wins.get(id);
        if (!tabs) throw new Error("No window with id: " + id);
        return { id, tabs: tabs.map((t) => ({ ...t })) };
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
          if (tabs.length === 0) tabs.push({ id: state.nextTab++, url: START_PAGE });
          return;
        }
        throw new Error("No tab with id: " + id);
      },
    },
  };
  return { api, wins, removed };
}

// What `release` does to our tabs (in background.js, unchanged) followed by the lease step.
async function release(
  b: ReturnType<typeof fakeBrowser>,
  windowId: number,
  ownedTabs: Set<number>,
  ownedWindows: Set<number>,
) {
  for (const id of [...ownedTabs]) {
    try { await b.api.tabs.remove(id); } catch (e) {}
    ownedTabs.delete(id);
  }
  return releaseWindow(b.api, windowId, { ownedTabs, ownedWindows, ourOrigin: OUR_ORIGIN });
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

test("a window holding even one tab of Jay's is refused, never emptied", async () => {
  const b = fakeBrowser();
  const ownedTabs = new Set<number>();
  const ownedWindows = new Set<number>();
  const win = await b.api.windows.create();
  ownedWindows.add(win.id);
  const ours = await b.api.tabs.create({ windowId: win.id, url: OUR_ORIGIN + "shell.html" });
  ownedTabs.add(ours.id);
  const his = await b.api.tabs.create({ windowId: win.id, url: "https://example.com/notes" });

  const lease = await release(b, win.id, ownedTabs, ownedWindows);

  expect(lease.windowRemoved).toBe(false);
  expect(b.removed).toEqual([]);           // the window is still there
  expect(b.wins.has(win.id)).toBe(true);
  expect(b.wins.get(win.id)!.map((t) => t.id)).toEqual([his.id]);
  expect(String(lease.why)).toContain("not ours");
});

test("a window that is already gone is reported, not thrown", async () => {
  const b = fakeBrowser();
  const lease = await releaseWindow(b.api, 404, { ownedTabs: new Set(), ownedWindows: new Set(), ourOrigin: OUR_ORIGIN });
  expect(lease.windowRemoved).toBe(false);
  expect(b.removed).toEqual([]);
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

  // One tab of Jay's and the window stays, with the reason and what was kept.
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
