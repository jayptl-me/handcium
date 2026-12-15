// A sweep that closes "empty" windows must never close a window a person just opened.
//
// 3 Dec 2026: `tidy_windows {orphans:true}` closed any unfocused single-tab window whose URL
// was not http/file. In Dia that is the start page a window parks when its last tab closes;
// in plain Chrome the same test matches a stranger's New Tab window. The rule now needs
// positive evidence: the tab must show a page this extension serves.
//
// Run with: bun test tests/page_kind.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import {
  isClosableOrphan, isEmptyShell, isWebPage, pageKind, sweepableEmpty, tidyDecision,
} from "../extension/page-kind.js";

const OURS = "chrome-extension://abcdefghijklmnop/shell.html";
const OUR_ORIGIN = "chrome-extension://abcdefghijklmnop/";

test("a real page is never empty and never closed by a sweep", () => {
  for (const url of ["http://127.0.0.1:9777/health", "https://chatgpt.com/c/1",
                     "file:///Users/x/notes.md", "HTTPS://EXAMPLE.COM/"]) {
    expect(isWebPage(url)).toBe(true);
    expect(pageKind(url, OUR_ORIGIN)).toBe("web");
    expect(isEmptyShell(url, OUR_ORIGIN)).toBe(false);
    expect(isClosableOrphan(url, OUR_ORIGIN)).toBe(false);
  }
});

test("our own shell page is provably ours, so a forgotten window holding it may close", () => {
  expect(pageKind(OURS, OUR_ORIGIN)).toBe("ours");
  expect(isClosableOrphan(OURS, OUR_ORIGIN)).toBe(true);
  expect(isEmptyShell(OURS, OUR_ORIGIN)).toBe(true);
});

test("a New Tab or about:blank is reported, never closed - a person may have just opened it", () => {
  for (const url of ["about:blank", "about:blank#dia", "chrome://newtab/",
                     "chrome://startpage", "edge://newtab/", "brave://newtab"]) {
    expect(pageKind(url, OUR_ORIGIN)).not.toBe("ours");
    expect(isClosableOrphan(url, OUR_ORIGIN)).toBe(false);
  }
});

test("an extension page that is not ours is not closable by the sweep", () => {
  const other = "chrome-extension://dia-own-extension-id/claude";
  expect(pageKind(other, OUR_ORIGIN)).toBe("other");
  expect(isClosableOrphan(other, OUR_ORIGIN, "dia")).toBe(false);
  expect(isEmptyShell(other, OUR_ORIGIN)).toBe(true);
});

test("a start-page shell is its own evidence, whichever browser field is passed", () => {
  const diaStart = "chrome://start-page/7FA3C0C5-2023-4E0F";
  // This is the case that used to answer false and left the 25 windows behind: the user-agent
  // test was measured dead on this build (Dia reports a stock Chrome UA), so the URL has to be
  // the evidence. `browser` stays in the signature and cannot switch the rule off.
  for (const browser of [undefined, "", "chromium", "dia"]) {
    expect(isClosableOrphan(diaStart, OUR_ORIGIN, browser)).toBe(true);
    expect(tidyDecision({ focused: false, tabCount: 1, url: diaStart }, OUR_ORIGIN, browser))
      .toBe(true);
  }
});

test("the window in front, and a window with two tabs, are left alone", () => {
  const diaStart = "chrome://start-page/7FA3C0C5-2023-4E0F";
  expect(tidyDecision({ focused: true, tabCount: 1, url: diaStart }, OUR_ORIGIN, "chromium"))
    .toBe(false);
  expect(tidyDecision({ focused: false, tabCount: 2, url: diaStart }, OUR_ORIGIN, "chromium"))
    .toBe(false);
  expect(tidyDecision({ focused: false, tabCount: 0, url: diaStart }, OUR_ORIGIN, "chromium"))
    .toBe(false);
});

test("a New Tab or about:blank is never closable, whichever browser field is passed", () => {
  for (const url of ["chrome://newtab/", "chrome://new-tab-page/", "chrome://startpage",
                     "about:blank", "about:blank#dia", "edge://newtab/"]) {
    for (const browser of [undefined, "chromium", "dia"]) {
      expect(isClosableOrphan(url, OUR_ORIGIN, browser)).toBe(false);
      expect(tidyDecision({ focused: false, tabCount: 1, url }, OUR_ORIGIN, browser)).toBe(false);
    }
  }
});

test("our own shell.html is closable in any browser, as it was", () => {
  for (const browser of [undefined, "chromium", "dia"]) {
    expect(tidyDecision({ focused: false, tabCount: 1, url: OURS }, OUR_ORIGIN, browser)).toBe(true);
  }
});

test("another extension's id that merely starts with ours is not ours", () => {
  expect(isClosableOrphan("chrome-extension://abcdefghijklmnopqr/page.html", OUR_ORIGIN)).toBe(false);
});

test("unreadable URLs are never closable", () => {
  for (const url of ["", null, undefined, "not a url"]) {
    expect(isClosableOrphan(url, OUR_ORIGIN)).toBe(false);
    expect(isWebPage(url)).toBe(false);
  }
});

test("the negative control: the old rule WOULD have closed a New Tab window", () => {
  const oldRuleSaysEmpty = (u) => !/^(https?|file):/i.test(u || "");
  expect(oldRuleSaysEmpty("chrome://newtab/")).toBe(true);     // the hazard, stated
  expect(isClosableOrphan("chrome://newtab/", OUR_ORIGIN)).toBe(false);
  expect(oldRuleSaysEmpty("about:blank")).toBe(true);
  expect(isClosableOrphan("about:blank", OUR_ORIGIN)).toBe(false);
});

test("the multi-tab safety line is a decision a table can bite", () => {
  // Removing `if (tabCount !== 1) return false;` from page-kind.js must fail this test: a
  // window with our shell as tab 1 and any number of Jay's http tabs would otherwise close.
  const ok = { focused: false, tabCount: 1, url: OURS };
  expect(tidyDecision(ok, OUR_ORIGIN)).toBe(true);
  expect(tidyDecision({ ...ok, tabCount: 2 }, OUR_ORIGIN)).toBe(false);
  expect(tidyDecision({ ...ok, tabCount: 0 }, OUR_ORIGIN)).toBe(false);
  expect(tidyDecision({ ...ok, tabCount: 9 }, OUR_ORIGIN)).toBe(false);
  expect(tidyDecision({ ...ok, focused: true }, OUR_ORIGIN)).toBe(false);
  expect(tidyDecision({ ...ok, url: "https://chatgpt.com/c/1" }, OUR_ORIGIN)).toBe(false);
  expect(tidyDecision({ ...ok, url: "about:blank" }, OUR_ORIGIN)).toBe(false);
  // The start-page half is the URL's evidence, not the browser field's: measured 3 Dec 2026,
  // Dia reports a stock Chrome UA, so a `browser === 'dia'` gate can never fire there
  // (measured 3 Dec 2026; see the note in page-kind.js).
  const diaStart = "chrome://start-page/7FA3C0C5-2023-4E0F";
  expect(tidyDecision({ ...ok, url: diaStart }, OUR_ORIGIN, "dia")).toBe(true);
  expect(tidyDecision({ ...ok, url: diaStart }, OUR_ORIGIN, "chromium")).toBe(true);
  expect(tidyDecision({ ...ok, url: diaStart }, OUR_ORIGIN)).toBe(true);
});

test("the sweep is wired to the predicate, not to a copy of the old regex", () => {
  const src = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");
  expect(src).toContain("from './page-kind.js'");
  // The orphan close re-reads the live window and asks the pure decision, not a stale list.
  expect(src).toContain("tidyDecision({ focused: !!again.focused, tabCount: now.length, url: o.url }, OUR_ORIGIN, browser)");
  // A tab opened, a focus change or a URL change during the sweep skips the window.
  expect(src).toContain("if ((now[0] && (now[0].url || '')) !== o.url) continue;");
  // A stored tab id that no longer exists is dropped before it is trusted - through
  // `forgetTab`, so the owner map learns it too (pagehands P2, 4 Dec 2026).
  expect(src).toContain("const live = new Set((await chrome.tabs.query({})).map((t) => t.id));");
  expect(src).toContain("if (!live.has(id)) forgetTab(ownedTabs, owners, id);");
  // The decision is fed the browser it detected. That field is diagnostics only now: the
  // start-page half is read from the URL (page-kind.js), never gated on it.
  expect(src).toContain("isClosableOrphan(u, OUR_ORIGIN, browser)");
  expect(src).toContain("navigator.userAgent || '') ? 'dia' : 'chromium'");
  // Windows are born with our shell page, not about:blank, so a crash leaves evidence.
  expect(src).toContain("const SHELL_URL = chrome.runtime.getURL('shell.html');");
  // 3 validated targetUrl sites (covering claim, unscoped + scoped ensure_window, unscoped + scoped new_window)
  // plus create_tab => 6 `url: targetUrl,` sites total.
  expect(src.match(/cmd\.url \? validateWebUrl\(cmd\.url, '[^']+'\) : SHELL_URL/g)?.length).toBe(3);
  expect(src.match(/url: targetUrl,/g)?.length).toBe(6);
  expect(src).toContain("url: SHELL_URL, focused: false,");
  // The one inline web regex that used to define "empty" is gone from the tidy path.
  expect(src).not.toMatch(/const empty = tabs\.every\(\(t\) => \{\s*const u = t\.url/);
  // P9 (4 Dec 2026): the owned-window sweep asks the pure decision instead of keeping its own
  // copy of the rule. The copy it kept demanded that every tab be in `ownedTabs`, so Dia's
  // parked start page - a tab we never opened - refused the window for ever.
  expect(src).toContain("sweepableEmpty(tabs, (id) => ownedTabs.has(id), OUR_ORIGIN)");
});

// ------------------------------------------------------ the window we own, and its parked shell
//
// 4 Dec 2026, P9, measured: `tidy_windows` closed a window it remembers making only when EVERY
// tab in it was in `ownedTabs` (`background.js` 6c25f98:761/766). Dia parks its own start page,
// `chrome://start-page/<guid>`, as a NEW tab id in a window whose last tab closes - so after an
// agent released, `his.length === 1`, the window was refused, the orphan sweep skipped it (still
// in `ownedWindows`) and the claim survived while another agent's tab was in the window. The
// stray window the one-window rule exists to prevent, refused by the code that clears it.
//
// The decision is now `sweepableEmpty` in page-kind.js, where a test can ask it without chrome.
const START_PAGE = "chrome://start-page/7FA3C0C5-2023-4E0F";
const owns = (...ids: number[]) => {
  const set = new Set(ids);
  return (id: number) => set.has(id);
};

test("a window we own holding only a Dia start page is swept", () => {
  const r = sweepableEmpty([{ id: 5, url: START_PAGE }], owns(), OUR_ORIGIN);
  expect(r.his).toEqual([]);
  expect(r.empty).toBe(true);
});

test("a window we own holding our shell tab plus Dia's start page is swept", () => {
  const r = sweepableEmpty([{ id: 1, url: OURS }, { id: 5, url: START_PAGE }], owns(1), OUR_ORIGIN);
  expect(r.his).toEqual([]);
  expect(r.empty).toBe(true);
});

test("a window we own holding Dia's start page plus one http page is refused", () => {
  const hisPage = { id: 6, url: "https://chatgpt.com/c/1" };
  const r = sweepableEmpty([{ id: 5, url: START_PAGE }, hisPage], owns(), OUR_ORIGIN);
  expect(r.his.map((t: { id: number }) => t.id)).toEqual([6]);
  expect(r.empty).toBe(false);
});

test("about:blank is NOT exempt: a window we own holding only it is refused", () => {
  // Only `chrome://start-page/<guid>` is exempt (page-kind.js:11-22): it is the shell a fork
  // parks, which plain Chromium cannot render and web content cannot forge. `about:blank` is
  // what any window a person just opened shows, so it is not evidence of anything.
  const r = sweepableEmpty([{ id: 7, url: "about:blank" }], owns(), OUR_ORIGIN);
  expect(r.his.map((t: { id: number }) => t.id)).toEqual([7]);
  expect(r.empty).toBe(false);
});

test("the control: the same start-page input is refused once the exemption is removed", () => {
  // `background.js` at 6c25f98, verbatim, so this file cannot pass on an implementation that
  // never exempts anything: the two must disagree on exactly the start-page input.
  const withoutExemption = (tabs: Array<{ id: number; url: string }>, isOurs: (id: number) => boolean) => {
    const his = tabs.filter((t) => !isOurs(t.id));
    const empty = tabs.every((t) => isOurs(t.id) && !isWebPage(t.url));
    return { his, empty };
  };
  const tabs = [{ id: 5, url: START_PAGE }];
  expect(withoutExemption(tabs, owns()).empty).toBe(false);
  expect(sweepableEmpty(tabs, owns(), OUR_ORIGIN).empty).toBe(true);
  // And they agree wherever nothing is exempted: a web page refuses under both.
  const mixed = [{ id: 6, url: "http://127.0.0.1:9777/health" }];
  expect(withoutExemption(mixed, owns(6)).empty).toBe(false);
  expect(sweepableEmpty(mixed, owns(6), OUR_ORIGIN).empty).toBe(false);
});
