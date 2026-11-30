// The sites where dom_click and dom_fill may act, kept as functions so a test can bite
// them without Dia (1 Dec 2026).
//
// These two tools work through chrome.scripting, so a foreign extension frame in the tab
// cannot veto them the way it vetoes chrome.debugger. That same power means a wrong tab
// would get a real click. Only sites the owner named for a job are listed.

export const DOM_ACT_SITES = [/^https:\/\/app\.devin\.ai\//];

export const DOM_ACT_TOOLS = new Set(['dom_click', 'dom_fill']);

/** True only for an allowed site served over https. */
export function isDomActSite(url) {
  const u = String(url || '');
  return DOM_ACT_SITES.some((re) => re.test(u));
}

/** Why this act may not run on this page, or null when it may. */
export function domActRefusal(type, url) {
  if (isDomActSite(url)) return null;
  return `${type} acts only on app.devin.ai; this tab is on ${url || 'an unknown page'}. ` +
    'Nothing was clicked or typed.';
}
