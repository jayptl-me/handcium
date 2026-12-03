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

import { isDiaStartPage, pageKind } from './page-kind.js';

/**
 * May the window go, given what is in it? Pure, so a test can ask it without a browser:
 * `{remove: true}`, or `{remove: false, keptTabs, why}` naming what stopped it.
 */
export function releaseDecision(tabs, isOurs, ourOrigin) {
  const kept = [];
  for (const t of tabs || []) {
    if (isOurs(t.id)) continue;
    if (pageKind(t.url, ourOrigin) === 'ours') continue;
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
  const kept = [];
  for (const id of storedIds || []) {
    let win;
    try {
      win = await chromeApi.windows.get(id, { populate: true });
    } catch (e) {
      continue;
    }
    if (win && isClaimedWindow(win.tabs || [], isOurs)) kept.push(id);
  }
  return kept;
}

/**
 * Give the leased window back, called from `release` after our tabs are closed. Never throws:
 * a window that is already gone, or one the browser refuses, is reported in the reply rather
 * than failing a release whose tabs did close.
 */
export async function releaseWindow(chromeApi, windowId, { ownedTabs, ownedWindows, ourOrigin }) {
  let win;
  try {
    win = await chromeApi.windows.get(windowId, { populate: true });
  } catch (e) {
    return { windowRemoved: false, why: 'that window is already gone' };
  }
  const tabs = (win && win.tabs) || [];
  const decision = releaseDecision(tabs, (id) => ownedTabs.has(id), ourOrigin);
  if (!decision.remove) {
    return { windowRemoved: false, keptTabs: decision.keptTabs, why: decision.why };
  }
  for (const t of tabs) ownedTabs.delete(t.id);
  ownedWindows.delete(windowId);
  try {
    await chromeApi.windows.remove(windowId);
  } catch (e) {
    return { windowRemoved: false, why: 'the browser refused to close it: ' + String((e && e.message) || e) };
  }
  return { windowRemoved: true };
}
