// Tab ownership and sensitive-input redaction guards, kept pure (no chrome APIs) so unit tests
// can exercise every branch directly:
//
//     bun test tests/tab_ownership_guard.test.ts

import { isActablePage } from './dom-act-guard.js';

// Autocomplete tokens whose values carry credentials or payment secrets and must never be
// returned in plaintext by dom_read controls mode.
export const SENSITIVE_AUTOCOMPLETE_TOKENS = [
  'current-password',
  'new-password',
  'one-time-code',
  'cc-number',
  'cc-csc',
];

const SENSITIVE_AUTOCOMPLETE_SET = new Set(SENSITIVE_AUTOCOMPLETE_TOKENS);

/**
 * Why attach() may not drive this tab, or null when it may.
 * Allowed only for a tab we opened (ours) or one the owner explicitly named (force === true).
 */
export function attachRefusal(tabId, { ours = false, force = false, label = null } = {}) {
  if (ours || force === true) return null;
  return (
    'refusing to drive a tab we did not open: ' +
    JSON.stringify(label || tabId) +
    '. Pass force:true only once the user has named this tab'
  );
}

/**
 * Why dom_read may not read this tab, or null when it may.
 * Never reads non-web / privileged pages (chrome://, chrome-extension://, file://, about:),
 * even when force:true is passed. On web pages, requires ours or force === true.
 */
export function domReadRefusal(url, { ours = false, force = false, tabId = null } = {}) {
  if (!isActablePage(url)) {
    return `dom_read reads web pages only; this tab is on ${url || 'an unknown page'}.`;
  }
  if (ours || force === true) return null;
  return (
    `dom_read reads only a tab we opened, or one the owner named for this job; ` +
    `this tab (${url || tabId}) is the owner's. Pass force:true only once the owner has named it.`
  );
}

/**
 * True when a form control may hold a secret (password input or sensitive autocomplete token).
 */
export function isSensitiveInput({ type = '', autocomplete = '' } = {}) {
  if (String(type || '').trim().toLowerCase() === 'password') return true;
  const ac = String(autocomplete || '').trim().toLowerCase();
  if (!ac) return false;
  return ac.split(/\s+/).some((tok) => SENSITIVE_AUTOCOMPLETE_SET.has(tok));
}

/**
 * Format a control's value for dom_read controls mode.
 * Sensitive controls omit plaintext and return { value: null, redacted: true, valueLength }.
 */
export function redactControlValue(control, rawValue) {
  const raw = (rawValue ?? '').toString();
  if (isSensitiveInput(control)) {
    return { value: null, redacted: true, valueLength: raw.length };
  }
  return { value: raw.slice(0, 60) };
}
