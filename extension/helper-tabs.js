// Where a helper works when the browser cannot keep a window in the Dock.
//
// Some browsers ignore `state: 'minimized'`: the helper's window opens on the screen of whoever
// is working and stays there. In those a helper gets a background tab in a window that is
// already open. That window belongs to a person, so nothing here ever claims it, shows a tab in
// it or closes it; only the helper's own tab is ours.
//
// Pure functions, no chrome calls: bun test tests/helper_tabs.test.ts

/** Longer than the bridge's own ten minutes, so this only acts when the bridge could not. */
export const SILENT_MS = 15 * 60 * 1000;

/** The part of an address that says whose page it is; never the path, which can be private. */
export function originOf(url) {
  try {
    const u = new URL(url);
    return u.origin === 'null' ? u.protocol + u.pathname.slice(0, 40) : u.origin;
  } catch {
    return '';
  }
}

/** A window a person already has open, or null. The oldest one is the least likely to go away. */
export function hostWindow(windows, isOurs, preferred = null) {
  const open = (windows || []).filter((w) => w.type === 'normal' && !w.incognito && !isOurs(w.id));
  return (open.find((w) => w.id === preferred) || open.sort((a, b) => a.id - b.id)[0])?.id ?? null;
}

const sameTab = (record, tab) => !!tab && !!record.origin && originOf(tab.pendingUrl || tab.url) === record.origin;

/**
 * After the extension restarts: the records that still describe a tab we opened. A tab id alone
 * is no proof, so the page must also still be on the site we last saw there.
 */
export function provenRecords(records, tabs, isOurs) {
  const live = new Map(tabs.map((t) => [t.id, t]));
  return (Array.isArray(records) ? records : []).filter((r) => r && isOurs(r.id)
    && typeof r.agent === 'string' && r.agent && sameTab(r, live.get(r.id)));
}

/**
 * Our own tabs whose helper has been silent too long. A tab somebody is looking at is left
 * alone; in our own window the only tab is always the active one, so that does not count there.
 */
export function abandonedTabs(records, tabs, isOurWindow, now) {
  const live = new Map(tabs.map((t) => [t.id, t]));
  return records.filter((r) => {
    const tab = live.get(r.id);
    return sameTab(r, tab) && now - r.seen > SILENT_MS && (!tab.active || isOurWindow(tab.windowId));
  });
}
