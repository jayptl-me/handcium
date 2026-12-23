// Options page controller: view workerId, edit profileLabel and bridgeUrl.
// No inline JS (CSP-safe); validation lives in worker-identity.js.
import {
  loadIdentity,
  sanitizeProfileLabel,
  validateBridgeUrl,
  DEFAULT_BRIDGE_URL,
} from './worker-identity.js';

const $ = (id) => document.getElementById(id);
const workerIdEl = $('workerId');
const profileLabelEl = $('profileLabel');
const bridgeUrlEl = $('bridgeUrl');
const statusEl = $('status');
const form = $('settings-form');
const saveBtn = $('save');

function setStatus(text, kind = '') {
  statusEl.textContent = text;
  statusEl.className = kind;
}

async function ensureHostPermission(bridgeUrl) {
  const port = Number(new URL(bridgeUrl).port);
  if (port === 9777) return true;
  if (!chrome.permissions || typeof chrome.permissions.request !== 'function') return true;
  const origin = `${new URL(bridgeUrl).origin}/*`;
  if (typeof chrome.permissions.contains === 'function') {
    const already = await chrome.permissions.contains({ origins: [origin] }).catch(() => false);
    if (already) return true;
  }
  try {
    return await chrome.permissions.request({ origins: [origin] });
  } catch {
    return false;
  }
}

async function init() {
  const identity = await loadIdentity(chrome.storage.local);
  workerIdEl.value = identity.workerId;
  profileLabelEl.value = identity.profileLabel;
  bridgeUrlEl.value = identity.bridgeUrl || DEFAULT_BRIDGE_URL;
}

form.addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const profileLabel = sanitizeProfileLabel(profileLabelEl.value);
  const bridgeUrl = validateBridgeUrl(bridgeUrlEl.value);
  if (!bridgeUrl) {
    setStatus('Enter a loopback bridge URL such as http://127.0.0.1:9777.', 'err');
    bridgeUrlEl.focus();
    return;
  }
  saveBtn.disabled = true;
  try {
    const granted = await ensureHostPermission(bridgeUrl);
    if (!granted) {
      setStatus('Permission for that loopback origin was not granted.', 'err');
      return;
    }
    await chrome.storage.local.set({ profileLabel, bridgeUrl });
    profileLabelEl.value = profileLabel;
    bridgeUrlEl.value = bridgeUrl;
    setStatus('Saved.', 'ok');
  } catch (e) {
    setStatus('Could not save settings: ' + ((e && e.message) || e), 'err');
  } finally {
    saveBtn.disabled = false;
  }
});

init().catch((e) => setStatus('Could not load settings: ' + ((e && e.message) || e), 'err'));
