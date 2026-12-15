// Which tab is this command for (4 Dec 2026) - the extension half of the read race.
//
// The MCP server now stamps every command with the tab its caller attached to
// (`mcp_server.py` `_tabbed`, `dc78ff3`), so a command from that server always names a tab. But a
// command that names none still resolved to the worker's `lastTabId` (`background.js:643`) - the
// last tab *any* caller attached in this worker. With two agents in one browser that is the read
// race the desk measured: agent A asks for a page read with no tab, and gets the page agent B
// attached last.
//
// The fix is not "refuse every unnamed command": `status`, `list_windows`, `claim` and the window
// tools legitimately name no tab. It is identity. Every command already carries the agent that
// sent it (pagehands P1, `agent_lease.py`), so an unnamed command resolves to the tab *that caller*
// last named, and to nothing otherwise. A caller with no identity keeps the old last-attached
// path, because the live probes and `dia-agent`'s `tabdriver.call()` work that way and their proofs
// must keep working.
//
// Pure, no chrome calls, so a fake map drives every case:
//
//     bun test tests/command_tab.test.ts

/**
 * Resolve one command to a tab id, or to the refusal that says why it has none.
 *
 * @param {object}  input
 * @param {number|null} input.tabId       the tab the command names, if any
 * @param {string}  input.agent           who sent it ('' when the command has no identity)
 * @param {boolean} input.tabAgnostic     true for commands that never need a tab (status, claim…)
 * @param {Map}     input.lastForAgent    agent id -> the tab that agent last named on this worker
 * @param {function} input.isAttached     tab id -> is a debugger attached to it right now
 * @param {number|null} input.legacyLast  the worker's last attached tab, for callers with no identity
 * @returns {{tabId: number|null, record: string|null, refusal: string|null}}
 *   `record` is the agent whose last tab must now be this one; `refusal` is a sentence, never a guess.
 */
export function resolveCommandTab({ tabId, agent, tabAgnostic, lastForAgent, isAttached, legacyLast }) {
  const who = typeof agent === 'string' && agent ? agent : '';

  // A named tab is that tab's command, whoever sent it. The name is the caller's own claim; the
  // refusal for a tab we did not open lives in `attach` and is unchanged.
  if (tabId != null) return { tabId, record: who || null, refusal: null };

  if (who) {
    const own = lastForAgent instanceof Map ? lastForAgent.get(who) : undefined;
    if (own != null && isAttached(own)) return { tabId: own, record: null, refusal: null };
    if (tabAgnostic) return { tabId: null, record: null, refusal: null };
    // Another agent's tab is not a fallback. Saying so is the only honest answer: a guess here
    // reads somebody else's page, and a wrong tab id drives somebody else's page.
    return {
      tabId: null,
      record: null,
      refusal:
        `${who.slice(0, 8)} names no tab and has not attached to one here; name a tabId, or claim ` +
        `a tab first. Another caller's tab is never used for it.`,
    };
  }

  // No identity: fail closed for non-agnostic commands instead of falling back to legacyLast.
  if (tabAgnostic) return { tabId: null, record: null, refusal: null };
  return {
    tabId: null,
    record: null,
    refusal:
      'command has no agent and names no tab; pass an agent or name a tabId first. ' +
      "Another caller's tab is never used for it.",
  };
}
