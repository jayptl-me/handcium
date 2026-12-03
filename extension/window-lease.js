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
