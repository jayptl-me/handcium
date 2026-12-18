// Where the debugger-free acts may run, kept as functions so a test can bite them without Dia
// (1 Dec 2026; widened to every site on Jay's ask, 4 Dec 2026).
//
// dom_click, dom_fill and dom_key work through chrome.scripting, so a foreign extension frame in
// the tab cannot veto them the way it vetoes chrome.debugger (WhatsApp Web, 27 Nov). That same
// power means a wrong tab would get a real click. Two rules stand between them and that:
//   1. The tab. An act runs only on a tab we opened; an unowned tab is refused
//      (force:true alone is not sufficient), exactly like attach. app.devin.ai stays a standing named site.
//   2. A real send. A click on a Send control, or Enter in a message box, needs confirm:true,
//      and no act is ever a step in a batch, so that confirm is one a person saw (28 Nov).

// No standing origin may bypass tab ownership; unowned tabs require an explicit user-granted lease.
export const DOM_ACT_ORIGINS = [];

export const DOM_ACT_SITES = DOM_ACT_ORIGINS.map(
  (o) => new RegExp('^' + o.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '/'));

export const DOM_ACT_TOOLS = new Set(['dom_click', 'dom_fill', 'dom_key']);

/** True only for a standing named site served over https. */
export function isDomActSite(url) {
  const u = String(url || '');
  return DOM_ACT_SITES.some((re) => re.test(u));
}

/** A real web page: http or https. Never chrome://, an extension page, a file or about:. */
export function isActablePage(url) {
  return /^https?:\/\/[^/]/.test(String(url || ''));
}

/** Why this act may not run on this tab, or null when it may. */
export function domActRefusal(type, url, { ours = false, force = false, leased = false } = {}) {
  if (!isActablePage(url)) {
    return `${type} acts only on a web page; this tab is on ${url || 'an unknown page'}. ` +
      'Nothing was clicked or typed.';
  }
  if (ours || leased === true) return null;
  return `${type} acts only on a tab we opened, or an unowned tab with an explicit user-granted tab lease; ` +
    `this tab (${url}) is not owned and has no active tab lease` +
    `${force === true ? ' (force:true alone is not sufficient)' : ''}. ` +
    'Nothing was clicked or typed.';
}

// What a send looks like, as regex sources the page half (dom-page.js) compiles. A label that
// starts with one of these words sends something to other people; "Sender", "Posts" and
// "Comments" do not, because the word must end there. An icon or test id with "send" in it is
// a send button even with no label (WhatsApp's is an icon).
export const SEND_LABEL = /^\s*(send|post|reply|submit|comment|publish|tweet|senden|enviar|envoyer)\b(?!er)/i;
export const SEND_ICON = /(^|[-_\s])send([-_\s]|$)/i;

const MAX_ACT_BATCH_DEPTH = 8;

function findBlockedActStep(step, depth = 0) {
  if (!step || typeof step !== 'object') return null;
  if (depth > MAX_ACT_BATCH_DEPTH) return { kind: 'depth' };
  const t = String(step.type || '');
  if (DOM_ACT_TOOLS.has(t)) return { kind: 'act', type: t };
  if (t === 'dom_collect') return { kind: 'collect', type: t };
  if (t === 'batch' && Array.isArray(step.cmds)) {
    for (const c of step.cmds) {
      const hit = findBlockedActStep(c, depth + 1);
      if (hit) return hit;
    }
  }
  return null;
}

/**
 * Why this batch may not run, or null. An act is never a batch step: the tab and send checks
 * run per step, but a person reviewing the call sees one batch, not each act inside it.
 */
export function domActBatchRefusal(cmds) {
  const list = Array.isArray(cmds) ? cmds : [];
  for (let i = 0; i < list.length; i++) {
    const hit = findBlockedActStep(list[i], 0);
    if (!hit) continue;
    if (hit.kind === 'act') {
      return `batch step ${i} is a ${hit.type}: an act is never a step in a batch. Call it on its own.`;
    }
    if (hit.kind === 'collect') {
      return `batch step ${i} is a dom_collect: its walk can outlast the batch's own limit, so the ` +
        'rows would be lost. Call it on its own.';
    }
    if (hit.kind === 'depth') {
      return `batch step ${i} exceeds the maximum nested batch depth (${MAX_ACT_BATCH_DEPTH}). Call acts on their own.`;
    }
  }
  return null;
}
