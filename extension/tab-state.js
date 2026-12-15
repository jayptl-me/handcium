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

export function recordDebuggerEvent(tabStates, tabId, method, params, now = Date.now) {
  const st = getTabState(tabStates, tabId);
  if (method === 'Network.requestWillBeSent') {
    const r = st.net.get(params.requestId) || { requestId: params.requestId };
    r.url = params.request.url;
    r.method = params.request.method;
    r.type = params.type;
    r.reqHeaders = params.request.headers;
    st.net.set(params.requestId, r);
    return true;
  }
  if (method === 'Network.responseReceived') {
    const r = st.net.get(params.requestId) || { requestId: params.requestId };
    r.status = params.response.status;
    r.statusText = params.response.statusText;
    r.mimeType = params.response.mimeType;
    r.respHeaders = params.response.headers;
    if (!r.url) r.url = params.response.url;
    st.net.set(params.requestId, r);
    return true;
  }
  if (method === 'Network.loadingFinished') {
    const r = st.net.get(params.requestId);
    if (r) {
      r.finished = true;
      r.encodedBytes = params.encodedDataLength;
    }
    return true;
  }
  if (method === 'Network.loadingFailed') {
    const r = st.net.get(params.requestId);
    if (r) r.failed = params.errorText;
    return true;
  }
  if (method === 'Runtime.consoleAPICalled') {
    const text = (params.args || [])
      .map((a) => (a.value !== undefined ? String(a.value) : (a.description || a.type)))
      .join(' ');
    const stack = (params.stackTrace && params.stackTrace.callFrames || [])
      .map((f) => `${f.functionName || '(anonymous)'} ${f.url}:${f.lineNumber + 1}:${f.columnNumber + 1}`);
    pushConsoleEntry(st, { level: params.type, text, ts: now(), ...(stack.length ? { stack } : {}) });
    return true;
  }
  if (method === 'Log.entryAdded') {
    pushConsoleEntry(st, {
      level: params.entry.level || 'log',
      text: params.entry.text,
      url: params.entry.url,
      ts: now(),
    });
    return true;
  }
  if (method === 'Runtime.exceptionThrown') {
    const d = params.exceptionDetails;
    const desc = d.exception?.description || d.text || 'exception';
    pushConsoleEntry(st, {
      level: 'error',
      text: desc.slice(0, 400),
      ts: now(),
      url: d.url,
      line: d.lineNumber != null ? d.lineNumber + 1 : null,
      stack: (d.stackTrace?.callFrames || []).map(
        (f) => `${f.functionName || '(anonymous)'} ${f.url}:${f.lineNumber + 1}:${f.columnNumber + 1}`
      ),
    });
    return true;
  }
  if (method === 'Page.javascriptDialogOpening') {
    st.lastDialog = {
      type: params.type,
      message: params.message,
      defaultPrompt: params.defaultPrompt || '',
      url: params.url,
    };
    return true;
  }
  if (method === 'Input.dragIntercepted') {
    st.lastDrag = params.data;
    return true;
  }
  return false;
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
