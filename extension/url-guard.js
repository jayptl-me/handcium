// Shared URL scheme guard for extension navigation, tab listing, and debugger attach.
// Enforces a web-only (http:/https:) boundary for caller-supplied URLs while preserving
// empty tab placeholders (our shell.html and about:blank) during attach and allowing
// file: tabs only behind an explicit opt-in (allowFile === true).

const ABOUT_BLANK = /^about:blank(?:[?#].*)?$/i;

function parseUrl(rawUrl) {
  if (typeof rawUrl !== 'string') return null;
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  try {
    return new URL(trimmed);
  } catch {
    return null;
  }
}

function isHttpOrHttps(u) {
  return (u.protocol === 'http:' || u.protocol === 'https:') && Boolean(u.hostname);
}

function isOurShellUrl(rawUrl, ourOrigin) {
  if (typeof rawUrl !== 'string' || typeof ourOrigin !== 'string' || !ourOrigin) return false;
  const base = ourOrigin.endsWith('/') ? ourOrigin : `${ourOrigin}/`;
  const shellUrl = `${base}shell.html`;
  return rawUrl === shellUrl ||
    rawUrl.startsWith(`${shellUrl}?`) ||
    rawUrl.startsWith(`${shellUrl}#`);
}

/**
 * Validate a caller-supplied web URL. Accepts only http: and https: URLs with a non-empty host.
 * Returns the normalized URL string (u.href) or throws an Error naming the command.
 */
export function validateWebUrl(rawUrl, commandName) {
  const prefix = commandName ? `${commandName} ` : '';
  if (typeof rawUrl !== 'string' || !rawUrl.trim()) {
    throw new Error(`${prefix}url is not a valid URL`);
  }
  let u;
  try {
    u = new URL(rawUrl.trim());
  } catch {
    throw new Error(`${prefix}url is not a valid URL`);
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') {
    throw new Error(`${prefix}opens only http and https pages (got ${u.protocol})`);
  }
  if (!u.hostname) {
    throw new Error(`${prefix}url must include a host`);
  }
  return u.href;
}

/**
 * True when a tab URL may appear in list_tabs (and auto-attach candidate selection).
 * Allows http: and https: by default; allows file: only when opts.allowFile === true.
 */
export function isListableTabUrl(url, opts = {}) {
  const u = parseUrl(url);
  if (!u) return false;
  if (isHttpOrHttps(u)) return true;
  if (opts && opts.allowFile === true && u.protocol === 'file:') return true;
  return false;
}

/**
 * True when chrome.debugger may attach to a tab with this URL.
 * Allows http: and https: by default, our shell.html and about:blank placeholders for
 * newly created/claimed empty tabs, and file: only when opts.allowFile === true.
 */
export function isAttachableTabUrl(url, ourOrigin, opts = {}) {
  if (typeof url !== 'string') return false;
  const trimmed = url.trim();
  if (!trimmed) return false;
  if (isOurShellUrl(trimmed, ourOrigin)) return true;
  if (ABOUT_BLANK.test(trimmed)) return true;
  const u = parseUrl(trimmed);
  if (!u) return false;
  if (isHttpOrHttps(u)) return true;
  if (opts && opts.allowFile === true && u.protocol === 'file:') return true;
  return false;
}

/** The tab's address, or the one it is still loading when the page has not arrived yet. */
export function tabAddress(tab) {
  return tab?.url || tab?.pendingUrl || '';
}
