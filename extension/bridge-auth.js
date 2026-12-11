// Per-request HMAC-SHA256 mutual authentication between the browser extension
// and the local bridge server using Web Crypto (crypto.subtle).
//
// The raw bridge token is never sent on the wire by the extension:
//   - Request headers:  X-Bridge-Nonce, X-Bridge-Timestamp, X-Bridge-Sig
//   - Response header:  X-Bridge-Sig bound to the request nonce + raw response body
//
// A local port-9777 squatter cannot recover the token from signed requests and
// cannot forge a valid X-Bridge-Sig response header.

export const HEADER_NONCE = 'x-bridge-nonce';
export const HEADER_TIMESTAMP = 'x-bridge-timestamp';
export const HEADER_SIG = 'x-bridge-sig';

const encoder = new TextEncoder();

function toHex(bytes) {
  let out = '';
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0');
  }
  return out;
}

function fromHex(hex) {
  if (typeof hex !== 'string' || hex.length !== 64 || !/^[0-9a-fA-F]{64}$/.test(hex)) {
    return null;
  }
  const out = new Uint8Array(32);
  for (let i = 0; i < 32; i++) {
    out[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  }
  return out;
}

async function importHmacKey(token, usages) {
  return crypto.subtle.importKey(
    'raw',
    encoder.encode(token),
    { name: 'HMAC', hash: 'SHA-256' },
    false,
    usages,
  );
}

/** Generate a fresh 128-bit random hex nonce. */
export function generateNonce() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return toHex(bytes);
}

/** Compute lowercase hex HMAC-SHA256 over the canonical request string. */
export async function signRequest(token, method, pathAndQuery, timestamp, nonce) {
  if (!token) return '';
  const key = await importHmacKey(token, ['sign']);
  const msg = `req\n${String(method).toUpperCase()}\n${pathAndQuery}\n${timestamp}\n${nonce}`;
  const sig = await crypto.subtle.sign('HMAC', key, encoder.encode(msg));
  return toHex(new Uint8Array(sig));
}

/** Build per-request HMAC headers (never includes raw x-bridge-token). */
export async function buildAuthHeaders(token, method, pathAndQuery, opts = {}) {
  const nonce = opts.nonce || generateNonce();
  const timestamp = opts.timestamp != null
    ? String(opts.timestamp)
    : String(Math.floor(Date.now() / 1000));
  const sig = await signRequest(token, method, pathAndQuery, timestamp, nonce);
  return {
    nonce,
    timestamp,
    headers: {
      [HEADER_NONCE]: nonce,
      [HEADER_TIMESTAMP]: timestamp,
      [HEADER_SIG]: sig,
    },
  };
}

/** Compute lowercase hex HMAC-SHA256 over the canonical response string. */
export async function signResponse(token, nonce, rawBody) {
  if (!token || !nonce) return '';
  const key = await importHmacKey(token, ['sign']);
  const msg = `resp\n${nonce}\n${rawBody}`;
  const sig = await crypto.subtle.sign('HMAC', key, encoder.encode(msg));
  return toHex(new Uint8Array(sig));
}

/**
 * Constant-time verification of the server's X-Bridge-Sig response header
 * bound to the client nonce and exact raw response body.
 */
export async function verifyResponseSig(token, nonce, rawBody, sigHex) {
  if (!token || !nonce) return false;
  const sigBytes = fromHex(String(sigHex || '').trim());
  if (!sigBytes) return false;
  const key = await importHmacKey(token, ['verify']);
  const msg = `resp\n${nonce}\n${rawBody}`;
  return crypto.subtle.verify('HMAC', key, sigBytes, encoder.encode(msg));
}

/**
 * Perform a mutually authenticated fetch against the local bridge.
 * Sends per-request HMAC headers (never raw x-bridge-token) and drops any
 * response whose X-Bridge-Sig header is missing or invalid (returns null).
 */
export async function signedFetch(fetchFn, baseUrl, token, path, init = {}) {
  const method = (init.method || 'GET').toUpperCase();
  const { nonce, headers: authHeaders } = await buildAuthHeaders(token, method, path);
  const headers = {};
  if (init.headers) {
    for (const [k, v] of Object.entries(init.headers)) {
      if (k.toLowerCase() === 'x-bridge-token') continue;
      headers[k] = v;
    }
  }
  Object.assign(headers, authHeaders);

  const res = await fetchFn(baseUrl + path, { ...init, method, headers });
  const rawBody = await res.text();
  const serverSig = res.headers && typeof res.headers.get === 'function'
    ? (res.headers.get(HEADER_SIG) || '')
    : '';
  const valid = await verifyResponseSig(token, nonce, rawBody, serverSig);
  if (!valid) {
    return null;
  }
  return {
    status: res.status,
    body: rawBody,
    json() {
      return JSON.parse(rawBody);
    },
  };
}
