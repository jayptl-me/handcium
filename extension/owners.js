// Who may release a tab (4 Dec 2026, pagehands P1).
//
// Measured on this Mac: 14 live `mcp_server.py` processes share ONE global `ownedTabs` set
// (`background.js:66`), so a `release` (`:830-845`) closes every agent's tabs - including
// another session's chat mid-turn. That is why nobody called it, and why a release that
// punishes the caller could never be voluntary.
//
// So ownership gets an identity: `owners: Map<tabId, agentId>` beside the union. The union
// does not change shape - it is the refusal's witness at `background.js:855-858`, and the
// security property ("never drive a tab we did not open") stays exactly as it was.
//
// Pure functions, no chrome calls, so a fake-browser test can drive them:
//
//     bun test tests/owners.test.ts
//
// The map is deliberately NOT persisted. An agent id dies with its process, and a stale
// owner stored across a reload would let a new process release a tab it never opened.

/**
 * The agent that claimed this tab now owns it. The last claim wins: a tab id is reused by the
 * browser, and the agent that claimed it most recently is the one holding it now.
 * A missing or empty agent records nothing - a command with no identity cannot own a tab.
 */
export function recordOwner(owners, tabId, agent) {
  if (typeof agent === 'string' && agent) owners.set(tabId, agent);
  return owners;
}

/**
 * The tab ids a release may close, as an array.
 *
 * With an agent: only the tabs that agent owns. Another agent's tab, and a tab no one owns
 * (one opened before this change, or by `create_tab`), are left alone - the recovery for
 * those is the legacy path below or a person, never another process's guess, because a wrong
 * guess closes someone's work.
 *
 * With no agent: every owned tab, exactly today's behaviour.
 * LEGACY PATH, kept for probe compatibility: the live probes call `release` with no agent and
 * their proofs must keep working. `dia_release` (pagehands P2) will always send an agent.
 */
export function tabsForRelease(ownedTabs, owners, agent) {
  const all = [...ownedTabs];
  if (!(typeof agent === 'string' && agent)) return all;   // legacy path, see above
  return all.filter((id) => owners.get(id) === agent);
}

/** Forget a tab's owner. Called wherever a tab stops being ours, or a reused id inherits it. */
export function dropOwner(owners, tabId) {
  owners.delete(tabId);
  return owners;
}

/**
 * The tabs that are ours but carry no owner, so a release by name cannot close them (4 Dec 2026).
 *
 * Measured: `owners` is deliberately not persisted, so an extension reload empties it while the
 * union is restored from storage. Every tab a live `mcp_server.py` process claimed before that
 * reload is then ours and unattributable - `release` with that agent's id closes nothing and says
 * nothing, so the caller believes it cleaned up and two tabs stay open (measured: run 1 of
 * `logs/read-race-ext-live.log`, `A=[] B=[]`, two tabs left).
 *
 * This is a *report*, never a close: the caller learns which ids it must close by name, and the
 * refusal property is untouched. A tab owned by a different agent is attributed, not unattributed,
 * and is never listed here.
 */
export function unattributedFor(ownedTabs, owners, agent) {
  if (!(typeof agent === 'string' && agent)) return [];
  return [...ownedTabs].filter((id) => !owners.has(id));
}

/**
 * A tab stops being ours: gone from the union AND from the owner map, in one call
 * (pagehands P2, 4 Dec 2026).
 *
 * These were two lines at every call site and one was easy to forget - so a tab dropped from
 * the union stayed in the map, and a browser that reuses tab ids then handed the next tab that
 * id an owner that had already closed it (`tabsForRelease` would hand it to that agent).
 * Every removal goes through here; `tests/owners.test.ts` fails if `ownedTabs.delete(` comes
 * back anywhere in `extension/*.js` outside this file.
 *
 * Both arguments are required: a caller that leaves the map out is a caller about to leak an
 * owner, and a TypeError here is louder than a release that quietly closes too much.
 */
export function forgetTab(ownedTabs, owners, tabId) {
  ownedTabs.delete(tabId);
  dropOwner(owners, tabId);
}
