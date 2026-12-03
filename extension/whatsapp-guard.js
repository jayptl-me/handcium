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

/** Types that are a real send: never allowed as a step inside a batch. */
export const SEND_TYPES = new Set(['dom_send']);

/** Types that reload the extension: never allowed as a step inside a batch either. */
export const RELOAD_TYPES = new Set(['reload_extension']);

/** True when this step is a reload, or a batch carrying one at any depth. */
function carriesReload(step, depth = 0) {
  if (!step || typeof step !== 'object' || depth > 4) return false;
  const kind = String(step.type || '');
  if (RELOAD_TYPES.has(kind)) return true;
  if (kind === 'batch' && Array.isArray(step.cmds)) {
    return step.cmds.some((c) => carriesReload(c, depth + 1));
  }
  return false;
}

/**
 * Why this batch may not run, or null when it may. A send carries its own confirm, and a
 * confirm inside a batch is a confirm nobody was shown. A reload tears the worker down
 * mid-batch, so it waits for `/health` to show inflight 0 like a bare one (3 Dec 2026).
 */
export function batchRefusal(cmds) {
  const list = Array.isArray(cmds) ? cmds : [];
  for (let i = 0; i < list.length; i++) {
    const step = list[i] || {};
    if (SEND_TYPES.has(String(step.type || ''))) {
      return `batch step ${i} is a ${step.type}: a send is never a step in a batch, because a ` +
        `confirm inside a batch is a confirm nobody saw. Call ${step.type} on its own, after ` +
        `the person you are talking for has said yes.`;
    }
    if (carriesReload(step)) {
      return `batch step ${i} is a reload_extension: a reload is never a step in a batch, ` +
        `because it tears the worker down mid-batch. Call it on its own once /health shows ` +
        `inflight 0.`;
    }
  }
  return null;
}
