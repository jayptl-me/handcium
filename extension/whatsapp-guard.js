// The WhatsApp rules, kept as functions so a test can bite them without Dia.
//
// Two things went wrong on 28 Nov and both are cheap to keep shut:
//   1. dom_send looks for "#main footer button[aria-label=Send]", which any page with a
//      Send button satisfies. Driving the wrong tab once sent the wrong thing.
//   2. `batch` runs whatever steps it is given, so a caller could put a send inside one
//      and never show a person a confirm.
// Errors are plain English because a model reads them.

export const WHATSAPP_ORIGIN = /^https:\/\/web\.whatsapp\.com\//;

/** True only for a page served by web.whatsapp.com over https. */
export function isWhatsAppUrl(url) {
  return WHATSAPP_ORIGIN.test(String(url || ''));
}

/** The tools that only make sense on the WhatsApp page. */
export const WHATSAPP_TOOLS = new Set(['dom_search', 'dom_type', 'dom_send', 'dom_open_chat']);

export function needsWhatsAppPage(type) {
  return WHATSAPP_TOOLS.has(String(type || ''));
}

/** Types that are a real send or page input: never allowed as a step inside a batch. */
export const SEND_TYPES = new Set(['dom_send', 'dom_type', 'act', 'click', 'fill', 'type', 'press']);

/** Types that reload the extension: never allowed as a step inside a batch either. */
export const RELOAD_TYPES = new Set(['reload_extension']);

const MAX_BATCH_DEPTH = 8;

/**
 * Why a WhatsApp DOM tool may not run on this tab, or null when it may.
 * Enforces both tab ownership and the https://web.whatsapp.com/ origin.
 */
export function whatsAppTabRefusal(type, url, { ours = false } = {}) {
  if (!ours) {
    return `${type} acts only on a tab owned by this session; this tab is not owned. ` +
      'Nothing was typed or sent.';
  }
  if (!isWhatsAppUrl(url)) {
    return `${type} is for web.whatsapp.com only; this tab is on ` +
      `${url || 'an unknown page'}. Nothing was typed or sent.`;
  }
  return null;
}

/**
 * Why dom_type may not insert this text, or null when it may.
 * A line break in a WhatsApp composer can submit the message, so [\r\n] needs confirm:true.
 */
export function whatsAppTypeRefusal(text, { confirm = false } = {}) {
  if (/[\r\n]/.test(String(text || '')) && confirm !== true) {
    return 'a line break in a message box can send it; pass confirm:true only after the ' +
      'person you are talking for has said yes. Nothing was typed or sent.';
  }
  return null;
}

/** Recursively locate any blocked send, input, or reload step inside a batch. */
function findBlockedStep(step, depth = 0) {
  if (!step || typeof step !== 'object') return null;
  if (depth > MAX_BATCH_DEPTH) return { kind: 'depth' };
  const kind = String(step.type || '');
  if (SEND_TYPES.has(kind)) return { kind: 'send', type: kind };
  if (RELOAD_TYPES.has(kind)) return { kind: 'reload', type: kind };
  if (kind === 'batch' && Array.isArray(step.cmds)) {
    for (const c of step.cmds) {
      const hit = findBlockedStep(c, depth + 1);
      if (hit) return hit;
    }
  }
  return null;
}

/**
 * Why this batch may not run, or null when it may. A send or input action carries its own
 * confirm or changes the page, and a confirm inside a batch is a confirm nobody was shown.
 * A reload tears the worker down mid-batch, so it waits for `/health` to show inflight 0
 * like a bare one (3 Dec 2026). Recurses into nested batches so none of these can be buried.
 */
export function batchRefusal(cmds) {
  const list = Array.isArray(cmds) ? cmds : [];
  for (let i = 0; i < list.length; i++) {
    const hit = findBlockedStep(list[i], 0);
    if (!hit) continue;
    if (hit.kind === 'send') {
      return `batch step ${i} carries ${hit.type}: a send or input action is never a step in a batch, ` +
        `because a confirm inside a batch is a confirm nobody saw. Call ${hit.type} on its own, after ` +
        `the person you are talking for has said yes.`;
    }
    if (hit.kind === 'reload') {
      return `batch step ${i} is a reload_extension: a reload is never a step in a batch, ` +
        `because it tears the worker down mid-batch. Call it on its own once /health shows ` +
        `inflight 0.`;
    }
    if (hit.kind === 'depth') {
      return `batch step ${i} exceeds the maximum nested batch depth (${MAX_BATCH_DEPTH}). ` +
        'Flatten the batch and call actions on their own.';
    }
  }
  return null;
}
