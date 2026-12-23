// Per-tab CDP capture and interception state.
//
// Worker-global singletons (`net`, `consoleLog`, `mockRules`, `lastDialog`, `lastDrag`,
// `initScripts`) leaked cookies, headers, console output, and fetch mocks across concurrent
// attached tabs. Keeping every tab's state in a Map keyed by `tabId` isolates concurrent
// sessions and lets detach/remove reclaim memory cleanly.
//
// Pure functions, no chrome calls, so Bun tests can drive them without a browser:
//
//     bun test tests/tab_state.test.ts

export const MAX_LOG = 500;

export function createTabState() {
  return {
    net: new Map(),      // requestId -> record
    consoleLog: [],      // {level, text, ts, stack?, url?, line?}
    mockRules: [],       // [{urlPattern, status, body, headers, contentType}]
    lastDialog: null,
    lastDrag: null,
    initScripts: [],     // ids from Page.addScriptToEvaluateOnNewDocument
  };
}

export function getTabState(tabStates, tabId) {
  let st = tabStates.get(tabId);
  if (!st) {
    st = createTabState();
    tabStates.set(tabId, st);
  }
  return st;
}

export function clearTabCapture(tabStates, tabId) {
  const st = getTabState(tabStates, tabId);
  st.net.clear();
  st.consoleLog.length = 0;
  st.lastDialog = null;
  return st;
}

export function deleteTabState(tabStates, tabId) {
  return tabStates.delete(tabId);
}

export function pushConsoleEntry(state, entry, maxLog = MAX_LOG) {
  state.consoleLog.push(entry);
  if (state.consoleLog.length > maxLog) {
    state.consoleLog.splice(0, state.consoleLog.length - maxLog);
  }
}

const frameLines = (trace) => (trace?.callFrames || []).map(
  (f) => `${f.functionName || '(anonymous)'} ${f.url}:${f.lineNumber + 1}:${f.columnNumber + 1}`);

// What console.log was given, as one line: plain values as text, objects by description.
const argText = (arg) => ('value' in arg && arg.value !== undefined ? String(arg.value) : arg.description || arg.type);

// Events about one request arrive separately and sometimes out of order.
function mergeRequest(st, requestId, facts) {
  const known = st.net.get(requestId) || { requestId };
  st.net.set(requestId, Object.assign(known, facts));
}

const RECORDERS = {
  'Network.requestWillBeSent'(st, { requestId, request, type }) {
    mergeRequest(st, requestId, { url: request.url, method: request.method, type, reqHeaders: request.headers });
  },
  'Network.responseReceived'(st, { requestId, response }) {
    const { status, statusText, mimeType, headers } = response;
    mergeRequest(st, requestId, {
      status, statusText, mimeType, respHeaders: headers, url: st.net.get(requestId)?.url || response.url,
    });
  },
  'Network.loadingFinished'(st, { requestId, encodedDataLength }) {
    if (st.net.has(requestId)) mergeRequest(st, requestId, { finished: true, encodedBytes: encodedDataLength });
  },
  'Network.loadingFailed'(st, { requestId, errorText }) {
    if (st.net.has(requestId)) mergeRequest(st, requestId, { failed: errorText });
  },
  'Runtime.consoleAPICalled'(st, { type, args, stackTrace }, now) {
    const entry = { level: type, text: (args || []).map(argText).join(' '), ts: now() };
    const stack = frameLines(stackTrace);
    if (stack.length) entry.stack = stack;
    pushConsoleEntry(st, entry);
  },
  'Log.entryAdded'(st, { entry }, now) {
    pushConsoleEntry(st, { level: entry.level || 'log', text: entry.text, url: entry.url, ts: now() });
  },
  'Runtime.exceptionThrown'(st, { exceptionDetails: d }, now) {
    pushConsoleEntry(st, {
      level: 'error',
      text: (d.exception?.description || d.text || 'exception').slice(0, 400),
      ts: now(),
      url: d.url,
      line: d.lineNumber != null ? d.lineNumber + 1 : null,
      stack: frameLines(d.stackTrace),
    });
  },
  'Page.javascriptDialogOpening'(st, { type, message, defaultPrompt, url }) {
    st.lastDialog = { type, message, defaultPrompt: defaultPrompt || '', url };
  },
  'Page.javascriptDialogClosed'(st) {
    st.lastDialog = null;
  },
  'Input.dragIntercepted'(st, { data }) {
    st.lastDrag = data;
  },
};

// True when the event was one we keep; the caller handles the rest.
export function recordDebuggerEvent(tabStates, tabId, method, params, now = Date.now) {
  const st = getTabState(tabStates, tabId);
  if (!Object.hasOwn(RECORDERS, method)) return false;
  RECORDERS[method](st, params, now);
  return true;
}

// The newest requests that match, oldest first. Headers only on request: they are large and
// often carry a login.
export function networkRows(st, { filter, failedOnly, headers, limit } = {}) {
  const wanted = (r) => (!filter || (r.url || '').includes(filter)) && (!failedOnly || Boolean(r.failed));
  return [...(st?.net.values() || [])].filter(wanted).slice(-(limit || 50)).map((r) => {
    const row = {
      requestId: r.requestId, method: r.method, status: r.status, statusText: r.statusText,
      type: r.type, mimeType: r.mimeType, bytes: r.encodedBytes, failed: r.failed || null,
      url: (r.url || '').slice(0, 300),
    };
    if (headers) Object.assign(row, { requestHeaders: r.reqHeaders || {}, responseHeaders: r.respHeaders || {} });
    return row;
  });
}

function escapeRx(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

export function matchMockRule(rules, url) {
  return (rules || []).find((r) => {
    if (!r.urlPattern) return false;
    if (r.urlPattern.startsWith('*') || r.urlPattern.includes('*')) {
      const rx = new RegExp('^' + r.urlPattern.split('*').map(escapeRx).join('.*') + '$');
      return rx.test(url);
    }
    return url.includes(r.urlPattern);
  }) || null;
}

function encodeBase64Utf8(str) {
  const bytes = new TextEncoder().encode(str);
  let binary = '';
  for (let i = 0; i < bytes.length; i++) {
    binary += String.fromCharCode(bytes[i]);
  }
  return btoa(binary);
}

export function buildInterceptCommand(rules, p) {
  const rule = matchMockRule(rules, p.request.url);
  if (!rule) {
    return { method: 'Fetch.continueRequest', params: { requestId: p.requestId } };
  }
  const body = rule.body == null ? '' : String(rule.body);
  return {
    method: 'Fetch.fulfillRequest',
    params: {
      requestId: p.requestId,
      responseCode: Number(rule.status || 200),
      responseHeaders: Object.entries(rule.headers || { 'content-type': rule.contentType || 'application/json' })
        .map(([name, value]) => ({ name, value: String(value) })),
      body: encodeBase64Utf8(body),
    },
  };
}
