// What a tab is showing, for one decision only: may a window be closed as an empty shell
// of ours, or is it somebody's window that must never be touched?
//
// Written 3 Dec 2026 after the portability review: `tidy_windows` with `orphans:true`
// treated "not http/file" as "empty", which is true in Dia (it parks its start page in a
// window whose last tab closed) and false in plain Chrome, where the same test matches a
// person's just-opened New Tab window. A sweep may only close a window nobody remembers
// when the page in it is provably served by this extension.

const WEB = /^(https?|file|ftp):/i;
// The shell a window parks when its last tab closes. `chrome://start-page/<guid>` is a
// Chromium *fork's* own host: `start-page` appears nowhere in Chromium's
// `chrome/common/webui_url_constants.h` (main and the 120.0.6099.109 tag), so plain Chrome
// cannot render it, its New Tab being `chrome://newtab/` or `chrome://new-tab-page/`. Arc
// parks the same URL, which is why `isClosableOrphan`'s comment calls this "a Chromium fork
// that parks its start page here" and not "Dia uniquely".
// Measured 3 Dec 2026: Dia reports a stock Chrome UA, so only the URL can be evidence.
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

/**
 * A Chromium fork's own start page, the shell it parks in a window whose last tab closed
 * (`chrome://start-page/<guid>`). Plain Chromium has no such URL, so this cannot be a
 * stranger's New Tab; Arc parks the same one, so the rule reads "a fork that does this".
 */
export function isDiaStartPage(url) {
  return DIA_START.test(url || '');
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
 * page this extension serves, or a `chrome://start-page/<guid>` shell, which is what a window
 * parks when its last tab closes (the 25-window pile Jay found, 3 Dec 2026).
 *
 * THE URL IS THE EVIDENCE. The user-agent test that used to gate the second half was measured
 * dead on this build (measured 3 Dec 2026): Dia reports a stock
 * Chrome UA - `Chrome/158.0.0.0`, UA-CH brand `Chromium`, vendor `Google Inc.` - so
 * `browser === 'dia'` could never be true inside Dia, and that half of the rule never fired.
 * `chrome://start-page/` is not a Chromium URL at all (see `DIA_START` above), so a stranger's
 * New Tab window cannot hold it and web content cannot forge a chrome:// URL. `browser` stays
 * in the signature because callers pass it; it can no longer switch this rule off.
 *
 * Honest residual: Arc and some other Chromium forks park the same URL, so this rule means "a
 * Chromium fork that parks its start page here", not "Dia uniquely". Still safe: plain Chrome
 * cannot show that URL, and a page cannot navigate itself to a `chrome://` one.
 */
export function isClosableOrphan(url, ourOrigin, browser) {
  if (pageKind(url, ourOrigin) === 'ours') return true;
  return isDiaStartPage(url);
}

/**
 * May `tidy_windows` close a window it remembers making? The whole decision, pure, so a test can
 * ask it without chrome.
 *
 * A tab is ours-to-close when we opened it (`isOurs(t.id)`) OR when it is Dia's parked start
 * page. That second half is the fix for 4 Dec 2026 (P9): Dia puts its start page - a tab this
 * extension never created, and so never in `ownedTabs` - into a window whose last tab closes.
 * The old inline test demanded every tab be in `ownedTabs`, so once an agent released, the
 * shared window held exactly one tab we did not own, `his` was never empty, and the sweep
 * refused the window for ever while the orphan sweep skipped it (still in `ownedWindows`).
 *
 * `empty` means every tab is ours-to-close and none is a real web page. A tab of somebody's
 * that is a real page keeps `his` non-empty, and a non-web page that is not a start page
 * (`about:blank`, a New Tab) also keeps it non-empty: only the `chrome://start-page/<guid>`
 * shell is exempt, because only that URL is a fork's parked tab rather than a window a person
 * just opened (see `DIA_START` above). The window itself must be one we remember making; that
 * is the caller's `ownedWindows` check, not this function's.
 */
export function sweepableEmpty(tabs, isOurs, ourOrigin) {
  const list = tabs || [];
  const his = list.filter((t) => !isOurs(t.id) && !isDiaStartPage(t.url));
  // `isEmptyShell` is "not a real web page", for a window that is ours.
  const empty = his.length === 0 && list.every((t) => isEmptyShell(t.url, ourOrigin));
  return { his, empty };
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
