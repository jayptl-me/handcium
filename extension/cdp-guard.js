// Pure security guards for raw CDP dispatch and tab-scoped cookie operations.
// Kept dependency-free (no chrome.* calls) so Bun unit tests can verify every
// allow and refusal path without a live browser.

// Exact fail-closed allowlist of tab-scoped CDP methods used by Handcium callers.
// Never add Storage.*, Browser.*, Target.*, Fetch.*, Network.getAllCookies,
// Network.clearBrowserCookies, or DOM.setFileInputFiles here.
export const ALLOWED_CDP_METHODS = new Set([
  'CSS.enable',
  'CSS.getMatchedStylesForNode',
  'DOM.getBoxModel',
  'DOM.getDocument',
  'DOM.pushNodesByBackendIdsToFrontend',
  'DOM.resolveNode',
  'Emulation.clearDeviceMetricsOverride',
  'Emulation.setCPUThrottlingRate',
  'Emulation.setDeviceMetricsOverride',
  'Emulation.setEmulatedMedia',
  'Emulation.setGeolocationOverride',
  'Emulation.setUserAgentOverride',
  'Input.dispatchKeyEvent',
  'Input.dispatchMouseEvent',
  'Input.insertText',
  'Network.emulateNetworkConditions',
  'Network.setExtraHTTPHeaders',
  'Page.bringToFront',
  'Page.captureScreenshot',
  'Page.reload',
  'Runtime.callFunctionOn',
]);

/** True iff method is in the fail-closed CDP allowlist. */
export function isAllowedCdpMethod(method) {
  return typeof method === 'string' && ALLOWED_CDP_METHODS.has(method);
}

/** Refusal message when a CDP method is not allowlisted, or null when allowed. */
export function cdpMethodRefusal(method) {
  if (isAllowedCdpMethod(method)) return null;
  const label = typeof method === 'string' && method ? method : String(method ?? '');
  return `CDP method "${label}" is not allowed; only allowlisted tab-scoped methods may be called via cdp.`;
}

/**
 * Refusal message when the attached tab URL is not a valid http(s) page, or null when valid.
 */
export function cookieTabRefusal(url) {
  if (typeof url !== 'string' || !url) {
    return 'cookies requires an http or https page; this tab has no URL.';
  }
  let parsed;
  try {
    parsed = new URL(url);
  } catch {
    return `cookies requires an http or https page; this tab URL is invalid (${url}).`;
  }
  if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || !parsed.hostname) {
    return `cookies requires an http or https page; this tab is on ${url}.`;
  }
  return null;
}

function isIpHost(host) {
  return /^(\d+\.)+\d+$/.test(host) || host.includes(':');
}

/**
 * Refusal message when a cookie `set` target domain is outside the attached tab's host scope,
 * or null when allowed.
 *
 * Allows:
 *   - exact match with the attached tab hostname (including localhost and IP literals)
 *   - parent-domain match (e.g. "example.com" or ".example.com" for "app.example.com"),
 *     provided the target domain has at least one dot (never a bare TLD) and the tab host
 *     is not an IP literal.
 */
export function cookieDomainRefusal(tabUrl, domain) {
  const tabErr = cookieTabRefusal(tabUrl);
  if (tabErr) return tabErr;

  const tabHost = new URL(tabUrl).hostname.toLowerCase();
  if (typeof domain !== 'string' || !domain || /\s|[/:\\]/.test(domain)) {
    return `cookies set domain "${String(domain ?? '')}" is invalid for attached tab host "${tabHost}".`;
  }
  const lowered = domain.toLowerCase();
  const clean = lowered.startsWith('.') ? lowered.slice(1) : lowered;
  if (!clean || clean.startsWith('.') || clean.endsWith('.')) {
    return `cookies set domain "${domain}" is invalid for attached tab host "${tabHost}".`;
  }

  if (clean === tabHost) return null;
  if (!isIpHost(tabHost) && clean.includes('.') && tabHost.endsWith('.' + clean)) {
    return null;
  }

  return `cookies set domain "${domain}" is not allowed for attached tab host "${tabHost}".`;
}

/**
 * Return plaintext cookie values only for non-HttpOnly cookies.
 * HttpOnly cookies are always omitted even when values are requested.
 */
export function cookieValuesForExport(cookies) {
  const list = Array.isArray(cookies) ? cookies : [];
  return list
    .filter((c) => c && !c.httpOnly)
    .map((c) => ({ name: c.name, value: c.value }));
}
