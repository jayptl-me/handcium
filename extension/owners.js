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
// owner stored across a reload would let a new process release a tab it never opened. The
// reload's leftovers are re-owned at worker start instead, under the reserved `RECOVERED_OWNER`
// (`adoptUnattributed` below). The legacy selector is kept for offline probes. A recovered
// tab is not proof of ownership: the live bridge reports it but does not act on it.

/** Check the caller before using any legacy selector, including in nested batches. */
export function requireCleanupAgent(agent) {
  if (typeof agent !== 'string' || !agent.trim() || agent === RECOVERED_OWNER) {
    throw new Error('cleanup requires a named live agent');
  }
}

/** Both records must still agree at the instant the operation is dispatched. */
export function ownsLiveTab(ownedTabs, owners, agent, tabId) {
  requireCleanupAgent(agent);
  return Number.isSafeInteger(tabId) && tabId >= 0 && ownedTabs.has(tabId) && owners.get(tabId) === agent;
}

/**
 * The agent that claimed this tab now owns it. The last claim wins: a tab id is reused by the
 * browser, and the agent that claimed it most recently is the one holding it now.
 * A missing or empty agent records nothing - a command with no identity cannot own a tab.
 */
export function recordOwner(owners, tabId, agent) {
  // The reserved recovery id is not a name a caller may hold (5 Dec 2026, fix round 2): a process
  // that could claim a tab AS `recovered` would make every leftover its own to release, and the
  // id would stop meaning "nobody live claimed this". Adoption writes the id directly, so the
  // one path that must set it is not the one being refused.
  if (typeof agent === 'string' && agent && agent !== RECOVERED_OWNER) owners.set(tabId, agent);
  return owners;
}

/**
 * Legacy candidate selector, NOT authority to close. The live bridge checks ownsLiveTab
 * again before touching a candidate. The following describes only the selector.
 *
 * With an agent: only the tabs that agent owns. Another agent's tab, and a tab no one owns
 * (one opened before this change, or by `create_tab`), are left alone - the recovery for
 * those is the legacy path below or a person, never another process's guess, because a wrong
 * guess closes someone's work.
 *
 * With an agent and `includeRecovered`: also the tabs a worker-start adoption left under
 * `RECOVERED_OWNER` (5 Dec 2026, fix round 2). Still never another agent's tab. The flag is
 * the only way an identified caller reaches a recovered tab, so the plain release keeps the
 * refusal property exactly. A recovered tab may belong to a process that outlived the worker
 * restart (the owner record died with the worker, not the process), which is why this is an
 * explicit opt-in and not part of any default flow: the caller is asking to clear the leftovers
 * in the shared window, and the reply names every id it closed.
 *
 * With no agent: every owned tab, exactly today's behaviour - the flag changes nothing here.
 * LEGACY PATH, kept for offline probe compatibility. Live release rejects unnamed callers.
 */
export function tabsForRelease(ownedTabs, owners, agent, includeRecovered = false) {
  const all = [...ownedTabs];
  if (!(typeof agent === 'string' && agent)) return all;   // legacy path, see above
  return all.filter((id) => owners.get(id) === agent
    || (includeRecovered === true && owners.get(id) === RECOVERED_OWNER));
}

/** Forget a tab's owner. Called wherever a tab stops being ours, or a reused id inherits it. */
export function dropOwner(owners, tabId) {
  owners.delete(tabId);
  return owners;
}

/**
 * The reserved owner a worker start gives the tabs it has to re-own (5 Dec 2026, Jay's pick
 * "Adopt at startup").
 *
 * `owners` is deliberately not persisted, so a worker restart empties it while the union is
 * restored from storage: every tab a live process claimed before the restart is ours and owned
 * by nobody. Re-owning those under this id lets the bridge report them for manual review. The
 * id is not a name a caller may claim: `recordOwner` refuses it, so no process can make itself
 * the owner of every leftover and sweep them by accident.
 */
export const RECOVERED_OWNER = 'recovered';

/**
 * The owned tabs a release by this agent cannot attribute and must not close: no owner at all,
 * or the reserved `recovered` id left by a worker-start adoption.
 *
 * Measured: `owners` is deliberately not persisted, so an extension reload empties it while the
 * union is restored from storage. Every tab a live `mcp_server.py` process claimed before that
 * reload is then ours and unattributable - `release` with that agent's id closes nothing and says
 * nothing, so the caller believes it cleaned up and two tabs stay open (measured: run 1 of
 * `logs/read-race-ext-live.log`, `A=[] B=[]`, two tabs left).
 *
 * This is a *report*, never a close: the caller learns which ids need manual review, and the
 * refusal property is untouched. A tab owned by a different agent is attributed, not unattributed,
 * and is never listed here. A `recovered` tab is listed because its owner died with the previous
 * worker: a plain release never closes it, and staying silent about it would bring the measured
 * leak straight back.
 */
export function unattributedFor(ownedTabs, owners, agent) {
  if (!(typeof agent === 'string' && agent)) return [];
  return [...ownedTabs].filter((id) => !owners.has(id) || owners.get(id) === RECOVERED_OWNER);
}

/**
 * A worker start re-owns the tabs it finds owned but unattributed (5 Dec 2026, Jay's pick
 * "Adopt at startup"). Returns the ids it adopted, which is the receipt a caller may log.
 *
 * A bookkeeping claim only: nothing is closed, and the union is not touched - adoption reads it
 * and writes only the owner map. Only ids already in `ownedTabs` (tabs this extension opened)
 * can be claimed; a tab Jay opened is never in that set, so it can never be touched here. A tab
 * with a live owner is attributed and left alone, so a worker coming back while another agent is
 * mid-turn adopts the leftovers and nothing of the live agent's. Idempotent: running it twice
 * adopts nothing the second time, so one worker start is one adoption however often it is called.
 */
export function adoptUnattributed(ownedTabs, owners) {
  const adopted = [];
  for (const id of ownedTabs) {
    if (owners.has(id)) continue;
    // Written directly, not through `recordOwner`: that function refuses the reserved id, which
    // is the point (finding 7) - adoption is the one path allowed to set it.
    owners.set(id, RECOVERED_OWNER);
    adopted.push(id);
  }
  return adopted;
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
