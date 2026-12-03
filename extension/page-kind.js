// What a tab is showing, for one decision only: may a window be closed as an empty shell
// of ours, or is it somebody's window that must never be touched?
//
// Written 3 Dec 2026 after the portability review: `tidy_windows` with `orphans:true`
// treated "not http/file" as "empty", which is true in Dia (it parks its start page in a
// window whose last tab closed) and false in plain Chrome, where the same test matches a
// person's just-opened New Tab window. A sweep may only close a window nobody remembers
// when the page in it is provably served by this extension.

const WEB = /^(https?|file|ftp):/i;
// Dia parks its own start page in a window whose last tab closed. The URL shape is Dia's own
// (`chrome://start-page/<guid>`); plain Chrome's New Tab is `chrome://newtab`, a different
// string, and this rule is only consulted when the browser's own user agent says Dia anyway.
const DIA_START = /^chrome:\/\/start-page\//i;
const BLANK = [
  /^about:blank(?:[?#].*)?$/i,
  /^(?:chrome|edge|brave|opera|vivaldi):\/\/(?:newtab|startpage)/i,
];

/**
 * 'web'    a real page of someone's
 * 'ours'   a page this extension serves (shell.html) - provably the tool's own
 * 'blank'  the browser's own blank or start page
 * 'other'  another extension's page, or anything that cannot be read
 */
export function pageKind(url, ourOrigin) {
  const u = url || '';
  if (WEB.test(u)) return 'web';
  if (ourOrigin && u.startsWith(ourOrigin)) return 'ours';
  if (BLANK.some((re) => re.test(u))) return 'blank';
  return 'other';
}

/** True when the tab holds a real page, so its window is never "empty". */
export function isWebPage(url) {
  return pageKind(url, '') === 'web';
}

/**
 * A window this extension remembers making may be closed when every tab in it is ours and
 * none is a real page. Any browser page counts as empty here (Dia parks its own start page
 * in the window), because the window itself is ours and the tabs in it are ours.
 */
export function isEmptyShell(url, ourOrigin) {
  const kind = pageKind(url, ourOrigin);
  return kind === 'ours' || kind === 'blank' || kind === 'other';
}

/**
 * A window nobody remembers may be closed ONLY on positive evidence: its single tab shows a
 * page this extension serves, or - when the user agent says the browser is Dia - Dia's own
 * start page, which is the shell a window parks when its last tab closes (the 34-window pile
 * Jay found). In any other Chromium the answer is false, so a New Tab window is never closed.
 *
 * The Dia half is inference, not proof: that URL is also what a newly opened Dia window can
 * show before the owner navigates, and no cheap signal tells the two apart. The harm is capped
 * (an empty window), but do not describe it as proof.
 */
export function isClosableOrphan(url, ourOrigin, browser) {
  if (pageKind(url, ourOrigin) === 'ours') return true;
  return browser === 'dia' && DIA_START.test(url || '');
}

/**
 * May the orphan sweep close this window? The whole decision, so a test can ask it without a
 * browser: unfocused, exactly one tab, and that tab is a page we may close (see
 * `isClosableOrphan`). The caller re-reads all three from the live window immediately before
 * removing it; a window that gained a tab or focus since the sweep started is skipped.
 */
export function tidyDecision({ focused, tabCount, url }, ourOrigin, browser) {
  if (focused) return false;
  if (tabCount !== 1) return false;
  return isClosableOrphan(url, ourOrigin, browser);
}
