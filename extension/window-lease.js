// A session's window is a lease, not a home (3 Dec 2026, H31).
//
// Dia answers the closing of a window's last tab by putting its own start page in that window
// - a NEW tab id - instead of closing the window. So a session that claimed a tab, did its
// work and closed the tab left a window behind that was no longer "all ours": the tidy sweep
// refused it (it held a tab we never opened) and the orphan sweep could not prove it either
// (not `shell.html`, and the Dia-only half is dead on this build). 25 such windows were on
// Jay's Mac on 3 Dec 2026, and a looser sweep is not the answer: the leak is closed where it
// is made. `claim` hands the caller the window id, and `release` gives the window back.
//
// The guard is `close_window`'s: one tab of Jay's in the window and it is refused, not
// emptied - his work is not a side effect of our clean-up. What may stay in the window is
// wider than for a sweep nobody vouched for, because this is the window the caller was leased
// and it has just closed its tab: our own tabs, a page this extension serves, and Dia's parked
// start page are all a shell.
//
// Deciding at the right moment is part of the guard (3 Dec 2026, second pass): the parked tab
// is blank for a moment after our tab closes, so a refusal over a URL-less tab is re-read for
// ~1.5 s - and a tab with a real URL in it still refuses on the first read. See
// `releaseWindow`.

import { isDiaStartPage, pageKind } from './page-kind.js';
import { forgetTab, RECOVERED_OWNER } from './owners.js';

/**
 * May the window go, given what is in it? Pure, so a test can ask it without a browser:
 * `{remove: true}`, or `{remove: false, keptTabs, why}` naming what stopped it.
 *
 * `isShellYours(tabId)` is optional and defaults to "yes, any of ours is a shell". It exists for
 * one case (4 Dec 2026, P6): since every page hand shares ONE window, a tab showing our own
 * `shell.html` may belong to ANOTHER agent that has just claimed it and not yet navigated. That
 * tab looks exactly like a shell and must not be closed as one. The caller that knows who is
 * asking (pagedhands' `release`) passes a predicate that answers "is this shell mine?".
 */
export function releaseDecision(tabs, isOurs, ourOrigin, isShellYours = () => true) {
  const kept = [];
  for (const t of tabs || []) {
    if (isOurs(t.id)) continue;
    if (pageKind(t.url, ourOrigin) === 'ours' && isShellYours(t.id)) continue;
    if (isDiaStartPage(t.url)) continue;
    kept.push(t.id);
  }
  if (kept.length) {
    return { remove: false, keptTabs: kept,
             why: 'that window holds ' + kept.length + ' tab(s) that are not ours' };
  }
  return { remove: true };
}

/**
 * Is this window still ours? A stored window id is a claim, and a claim with none of our tabs
 * in it is not a claim (3 Dec 2026). Live: window 489959722 sat in `ownedWindows` while all
 * four of its tabs were Jay's (PrimeVideo, two billing consoles, a cloud console), because the
 * load path re-added every stored id the browser still answered for. `new_window` then refused
 * him a window and `tidy_windows` listed his window as ours; only `close_window`'s tab check
 * kept him safe, by accident.
 *
 * Deciding on tabs, not on the window, is what makes the orphan sweep work: Dia parks a
 * `chrome://start-page` tab in a window whose last tab closed, so a shell a crashed run left
 * has no tab of ours and is dropped here - which is exactly what lets the orphan sweep see it
 * (`background.js` skips anything still in `ownedWindows`) instead of being hidden by a claim
 * nobody holds. A live session's window still holds its claimed tab, so a reload mid-run keeps
 * its lease. Dropping a flag never touches the screen; the caller only forgets the window.
 */
export function isClaimedWindow(tabs, isOurs) {
  for (const t of tabs || []) if (isOurs(t.id)) return true;
  return false;
}

/**
 * The load path, pure enough to test with a fake browser: given the stored ids and a
 * chrome-like `{windows: {get}}`, return only the ids still worth claiming. Never throws for a
 * window that is gone (that is already a dropped claim) and never closes anything.
 */
export async function loadClaimedWindows(chromeApi, storedIds, isOurs) {
  return (await planWindowReuse(chromeApi, storedIds, isOurs)).kept;
}

/**
 * What to do with the stored window ids *now* - the same rule the load path applies, asked at
 * use time: which one may be reused, and which ids are no longer claims at all.
 *
 * Why it has to be asked again (5 Dec 2026): the set is written when a window is made and
 * read at worker start, but a session can lose its last tab while the worker is alive. Dia then
 * parks its own start page in that window, and the window is only Jay's - yet `ensure_window`
 * handed back the stored id on existence alone (`if (w) return { reused: true }`), so a caller
 * could be leased a window full of his tabs, and the stale id blocked `new_window`'s guard and
 * hid the shell from the orphan sweep. `kept` is in stored order, so the first is the one to
 * reuse and the result is reproducible; `drop` is for the caller to forget.
 */
export async function planWindowReuse(chromeApi, storedIds, isOurs) {
  const kept = [];
  const drop = [];
  for (const id of storedIds || []) {
    let win;
    try {
      win = await chromeApi.windows.get(id, { populate: true });
    } catch (e) {
      drop.push(id);          // the window is gone: a dropped claim, not an error
      continue;
    }
    if (win && isClaimedWindow(win.tabs || [], isOurs)) kept.push(id);
    else drop.push(id);
  }
  return { reuse: kept.length ? kept[0] : null, kept, drop };
}

/** Helper windows one worker may lease at once (15 Dec 2026, P2). */
export const AGENT_WINDOW_CAP = 2;

/**
 * One live leased window per agent, bounded (15 Dec 2026, P2). Pure, so the
 * allocation rule can be tested without a browser:
 *
 * - the agent already leases a window in `kept`: reuse it. A duplicate
 *   ensure is therefore idempotent, never a second window;
 * - the agent leases none and fewer than `cap` live leases exist: create;
 * - the cap is full of other agents' live leases: refuse, naming the wait.
 *
 * `kept` is planWindowReuse's live set, so a lease whose window Dia has
 * already taken back (not in `kept`) neither reuses nor spends a slot. Only
 * leases counted here are live; windows kept alive by `recovered` tabs hold
 * no lease until a live agent ensures one.
 *
 * `windowOwners` is a Map<windowId, agent>. Returns exactly one of
 * `{reuse: windowId, create: false}`, `{reuse: null, create: true}` or
 * `{reuse: null, create: false, refused: true, reason, fix}`.
 */
export function planAgentWindow({ kept = [], windowOwners = new Map(), agent, cap = AGENT_WINDOW_CAP }) {
  const live = (windowOwners && typeof windowOwners.entries === 'function')
    ? [...windowOwners.entries()].filter(([id]) => kept.includes(id))
    : [];
  if (agent) {
    const own = live.find(([, owner]) => owner === agent);
    if (own) return { reuse: own[0], create: false, refused: false };
  }
  if (live.length < cap) return { reuse: null, create: true, refused: false };
  return { reuse: null, create: false, refused: true,
           reason: 'window capacity (' + cap + ') reached',
           fix: 'wait for a helper to release its window' };
}

// ~1.5 s in 250 ms steps. The live park took one second to report its start page, so 1.5 s
// clears the observed race with half a second to spare, and stays well inside the 3 s `attach`
// already waits for a fresh tab's URL and the 40 s poll timeout.
const RETRY_DEADLINE_MS = 1500;
const RETRY_STEP_MS = 250;

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** A kept tab with no URL yet, or a bare about:blank: the browser is mid-park. */
function isUnresolved(url) {
  const u = url || '';
  return u === '' || /^about:blank(?:[?#].*)?$/i.test(u);
}

/** Every kept tab is unresolved. Any one real URL anywhere makes this false: refuse at once. */
function allUnresolved(tabs, keptTabs) {
  return keptTabs.every((id) => {
    const t = (tabs || []).find((x) => x.id === id);
    return isUnresolved(t && t.url);
  });
}

/**
 * Give the leased window back, called from `release` after our tabs are closed. Never throws:
 * a window that is already gone, or one the browser refuses, is reported in the reply rather
 * than failing a release whose tabs did close.
 *
 * THREE THINGS. The first two were measured live on 3 Dec 2026 and are needed before this could
 * be trusted; the third was measured live on 4 Dec 2026, when P5's shared window turned the
 * second one into a leak.
 *
 * 1. The decision must not be made too early. When `release` closes our tab, Dia parks its
 *    start page in that window in the same instant, and for a moment that parked tab is blank
 *    or has no URL at all. The first build read it in that instant, the guard correctly refused
 *    ("that window holds 1 tab(s) that are not ours") and one second later the same tab was
 *    `chrome://start-page/<guid>`: the loan was never given back. So a refusal is re-checked,
 *    but ONLY while every kept tab's URL is unresolved (empty or `about:blank`). That
 *    asymmetry is the whole safety argument: a kept tab with any real URL - `https://...`,
 *    `chrome://newtab`, any other extension's page - refuses on the FIRST read, with no wait
 *    and no retry, so the delay can never be used to walk a page of Jay's out of the decision.
 *    A blank tab that never resolves is refused at the deadline, exactly as before.
 *
 * 2. A refused window is still given up, so a window left holding only a parked start-page tab
 *    stops being claimed and the orphan sweep in `tidy_windows` (which skips windows still
 *    claimed) can see and clear it. Keeping a claim on a window we refused to close is how the
 *    25-shell leak hid from the sweep, one layer down.
 *
 * 3. UNLESS another agent is still working in it (pagehands P6/P7, 4 Dec 2026). Since P5 every
 *    page hand shares ONE window, so "refused" now has two causes that need opposite answers:
 *    a window holding Jay's page or a leftover start page is one to give up, but a window
 *    holding a tab another agent has claimed is a window still in service. Dropping the claim
 *    there made the next `ensure_window` open a SECOND window - measured live on 4 Dec 2026:
 *    after a refused release the shared window 489961881 was no longer ours and the next claim
 *    made a new one, which is the 32-window pile returning by a path P5 did not consider. The
 *    claim is the window's, not one caller's, so it survives while somebody else is in there.
 *    Honest residual: if that agent then dies without releasing, the claim outlives it until
 *    another release names the window. Filed as the next unit rather than hidden here.
 *
 * The guard itself (`releaseDecision`) is not touched, and no wait may change its answer into
 * a yes: each re-read asks it again, and only its own `remove: true` closes the window.
 *
 * `owners` is the map `release` uses (pagehands P2): a tab this closes also loses its owner, so
 * a reused tab id cannot inherit an agent that already gave the window back.
 */
export async function releaseWindow(chromeApi, windowId, { ownedTabs, ownedWindows, windowOwners, owners, ourOrigin, agent }) {
  // The ephemeral per-agent lease (15 Dec 2026, P2) goes wherever the window
  // claim goes: gone with the window, given up with a refused claim, or
  // removed with a closed window. A window still in service for another
  // agent keeps its claim, and its lease with it.
  const dropLease = () => { if (windowOwners) windowOwners.delete(windowId); };
  // Whose tab is it? Since P5 (4 Dec 2026) every page hand shares ONE window, so the union is
  // no longer a safe answer to "is this window still only ours": an agent's tab sitting beside
  // another agent's would have let either one close the window and take the other's page with
  // it. When the caller names an agent, only that agent's tabs (and shells) are ours. With no
  // agent, the legacy answer stands - every tab in the union is ours - because that is what an
  // older client and `close_window`'s own callers expect, and the probe that needs it names
  // itself.
  const named = typeof agent === 'string' && agent !== '';
  const isOurs = (id) => {
    if (!ownedTabs.has(id)) return false;
    if (!named) return true;                  // no caller named: the legacy answer
    return owners.get(id) === agent;
  };
  // A tab showing our own shell page is a shell only if nobody else has claimed it. One with no
  // owner was never claimed by an agent (the placeholder a window is born with, or a tab this
  // extension opened for itself), so it is safe to treat as a shell.
  const isShellYours = (id) => !named || owners.get(id) === agent || owners.get(id) === undefined;

  let win;
  try {
    win = await chromeApi.windows.get(windowId, { populate: true });
  } catch (e) {
    ownedWindows.delete(windowId); dropLease();          // the window is gone; the claim goes with it
    return { windowRemoved: false, why: 'that window is already gone' };
  }
  let tabs = (win && win.tabs) || [];
  let decision = releaseDecision(tabs, isOurs, ourOrigin, isShellYours);

  if (!decision.remove && allUnresolved(tabs, decision.keptTabs)) {
    const started = Date.now();
    while (Date.now() - started < RETRY_DEADLINE_MS) {
      await sleep(RETRY_STEP_MS);
      try {
        win = await chromeApi.windows.get(windowId, { populate: true });
      } catch (e) {
        ownedWindows.delete(windowId); dropLease();
        return { windowRemoved: false, why: 'that window is already gone' };
      }
      tabs = (win && win.tabs) || [];
      decision = releaseDecision(tabs, isOurs, ourOrigin, isShellYours);
      if (decision.remove) break;
      // A URL landed and it is not a start page: refuse now, do not keep waiting.
      if (!allUnresolved(tabs, decision.keptTabs)) break;
    }
  }

  if (!decision.remove) {
    // Still in service? A tab another agent has claimed means the shared window is somebody
    // else's workplace right now, so the claim stays (note 3). Anything else - Jay's page, a
    // leftover start page - gives the claim up so the orphan sweep can clear it (note 2).
    // A tab a worker-start adoption re-owned (`recovered`) is NOT a live sharer (5 Dec 2026, fix
    // round 2, finding 3): keeping the claim for it would hide the window from both sweeps and
    // bring back the 25-shell leak. The tab is still never closed here - `isShellYours` refuses
    // a `recovered` shell, so the P6 hazard stays shut - the claim is simply given up.
    const sharedWith = named
      ? decision.keptTabs.filter((id) => owners.has(id)
        && owners.get(id) !== agent && owners.get(id) !== RECOVERED_OWNER)
      : [];
    if (!sharedWith.length) { ownedWindows.delete(windowId); dropLease(); }
    return { windowRemoved: false, keptTabs: decision.keptTabs, why: decision.why,
             ...(sharedWith.length ? { sharedWith } : {}) };
  }
  ownedWindows.delete(windowId); dropLease();
  for (const t of tabs) forgetTab(ownedTabs, owners, t.id);
  try {
    await chromeApi.windows.remove(windowId);
  } catch (e) {
    return { windowRemoved: false, why: 'the browser refused to close it: ' + String((e && e.message) || e) };
  }
  return { windowRemoved: true };
}
