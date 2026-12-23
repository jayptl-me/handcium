// Pure identity/config helpers for the multi-profile, multi-agent extension
// (Option A). No chrome.* calls here so the rules can be unit tested offline.
//
// A worker is identified by a stable 16-hex id stored in chrome.storage.local,
// an optional human profile label (e.g. "Work", "Ardia personal"), and the
// loopback bridge URL it polls.

export const DEFAULT_BRIDGE_URL = 'http://127.0.0.1:9777';
export const PROFILE_LABEL_MAX = 40;
const WORKER_ID_RE = /^[0-9a-f]{16}$/;
const CONTROL_CHARS_RE = /[\u0000-\u001f\u007f-\u009f]/g;
const LOOPBACK_HOSTS = new Set(['127.0.0.1', 'localhost', '[::1]']);

/** Trim, strip control characters, cap at 40 characters. */
export function sanitizeProfileLabel(s) {
  if (typeof s !== 'string') return '';
  return s.replace(CONTROL_CHARS_RE, '').trim().slice(0, PROFILE_LABEL_MAX);
}

/**
 * Validate a bridge base URL. Accepts only loopback HTTP origins with an
 * explicit port 1..65535 and no path, query, fragment or credentials.
 * Returns the normalized base URL (no trailing slash) or null if invalid.
 */
export function validateBridgeUrl(url) {
  if (typeof url !== 'string') return null;
  const raw = url.trim();
  if (!raw) return null;
  let u;
  try {
    u = new URL(raw);
  } catch {
    return null;
  }
  if (u.protocol !== 'http:') return null;
  if (u.username !== '' || u.password !== '') return null;
  if (!LOOPBACK_HOSTS.has(u.hostname)) return null;
  if (u.port === '') return null;
  if (!/^\d+$/.test(u.port)) return null;
  const port = Number(u.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
  if (u.pathname !== '/' || u.search !== '' || u.hash !== '') return null;
  // Reject a raw trailing path like "/foo" or "?" even if URL parsing hides it.
  const afterScheme = raw.slice(raw.indexOf('://') + 3);
  if (!/^(?:127\.0\.0\.1|localhost|\[::1\]):\d+\/?$/i.test(afterScheme)) return null;
  return `http://${u.hostname}:${port}`;
}

/** Encode the long-poll path. The exact string is signed and fetched verbatim. */
export function pollPath(workerId, profileLabel) {
  const id = encodeURIComponent(String(workerId || ''));
  const label = sanitizeProfileLabel(profileLabel);
  const profile = label ? `&profile=${encodeURIComponent(label)}` : '';
  return `/cmd?ack=1&scoped=1&worker=${id}${profile}`;
}

function generateWorkerId() {
  const bytes = new Uint8Array(8);
  crypto.getRandomValues(bytes);
  let out = '';
  for (let i = 0; i < bytes.length; i++) out += bytes[i].toString(16).padStart(2, '0');
  return out;
}

/**
 * Load the worker identity from chrome.storage.local (or a test double),
 * generating and persisting a stable 16-hex workerId on first run.
 */
export async function loadIdentity(storage) {
  let v = {};
  try {
    v = (await storage.get(['workerId', 'profileLabel', 'bridgeUrl'])) || {};
  } catch {
    v = {};
  }
  let workerId = typeof v.workerId === 'string' && WORKER_ID_RE.test(v.workerId) ? v.workerId : '';
  if (!workerId) {
    workerId = generateWorkerId();
    try {
      await storage.set({ workerId });
    } catch {}
  }
  const profileLabel = sanitizeProfileLabel(v.profileLabel);
  const bridgeUrl = validateBridgeUrl(v.bridgeUrl) || DEFAULT_BRIDGE_URL;
  return { workerId, profileLabel, bridgeUrl };
}
