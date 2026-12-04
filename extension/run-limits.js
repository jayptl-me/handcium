// Time limits for one command, so a hung command never blocks every command after it.
// The extension takes one command at a time; without a limit, one dom_read on a tab the
// browser froze waits for ever and nothing else runs until the worker dies (1 Dec 2026).

const DEFAULT_S = 45;
const MAX_MS = 300000;

/** dom_scroll's step count, 1 to 50; anything not a number is 1. */
export function scrollSteps(cmd) {
  const n = Number((cmd || {}).steps);
  return Number.isFinite(n) ? Math.max(1, Math.min(50, Math.floor(n))) : 1;
}

/** dom_scroll's wait between steps in ms, 0 to 5000; missing or not a number is 600. */
export function scrollWaitMs(cmd) {
  const v = (cmd || {}).waitMs;
  const n = Number(v);
  return v == null || !Number.isFinite(n) ? 600 : Math.max(0, Math.min(5000, n));
}

/**
 * How long dom_collect walks a list before it returns what it has, in ms: `budget` seconds,
 * 40 by default, 5 to 240. Always ends 15 s inside the command's own limit, so the rows read
 * so far come back instead of a timeout (4 Dec 2026). Call again to continue.
 */
export function collectBudgetMs(cmd) {
  const b = Number((cmd || {}).budget);
  return Math.max(5, Math.min(240, Number.isFinite(b) && b > 0 ? b : 40)) * 1000;
}

/** How long this command may run before the loop moves on, in ms. */
export function commandLimitMs(cmd) {
  const c = cmd || {};
  let s = DEFAULT_S;
  if (c.type === 'wait_for') s = (Number(c.timeout) > 0 ? Number(c.timeout) : 15) + 10;
  else if (c.type === 'tab_go') {
    const w = Number.isFinite(Number(c.wait)) ? Number(c.wait) : 15;
    s = Math.max(0, Math.min(30, w)) + 15;
  }
  else if (c.type === 'batch') s = 120;
  else if (c.type === 'dom_collect') s = collectBudgetMs(c) / 1000 + 15;
  else if (c.type === 'dom_scroll') s = Math.max(DEFAULT_S, (scrollSteps(c) * scrollWaitMs(c)) / 1000 + 15);
  return Math.min(MAX_MS, Math.max(5000, s * 1000));
}

// Tab-level commands are how a caller recovers a frozen tab, so they always run.
const TAB_LEVEL = new Set([
  'tab_go', 'close_tab', 'activate_tab', 'list_tabs', 'status', 'claim', 'create_tab',
  'release', 'detach', 'reload_extension',
]);

/** Why page work cannot run in this tab right now, or null. */
export function frozenTabRefusal(tab, type) {
  if (!tab || TAB_LEVEL.has(type)) return null;
  if (tab.discarded) {
    return `tab ${tab.id} was discarded by the browser to save memory, so nothing can run in it. ` +
      'Call tab_go with action reload on it (it stays in the background), then retry.';
  }
  if (tab.frozen) {
    return `tab ${tab.id} is frozen by the browser while it sits in the background, so page work would hang. ` +
      'Call tab_go with action reload on it, then retry.';
  }
  return null;
}

/** The command's result, or an error once `ms` pass. The work itself is not stopped. */
export async function runWithLimit(work, ms, label) {
  let timer;
  const limit = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new Error(
      `${label} did not finish in ${Math.round(ms / 1000)} s. It started, so it may still finish ` +
      'in the page: check the page before repeating it. A frozen background tab is the usual cause: ' +
      'tab_go with action reload, then retry.',
    )), ms);
  });
  try {
    return await Promise.race([work, limit]);
  } finally {
    clearTimeout(timer);
  }
}
