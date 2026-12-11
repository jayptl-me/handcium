// BUILD is stamped into every status reply so a test can tell a freshly
// reloaded worker from the old one still answering. Bump it on every change
// that a test depends on — and on every behaviour change, even one no test
// depends on: `2026-12-03-orphan-scope` sat unchanged across four commits
// (5d7ad42 → a33ef54) whose behaviour differed, so the string could not answer
// "which build is running" on 3 Dec 2026 and a live sweep contradicted the
// code on disk. The `status` reply's `browser` field is the second,
// shape-level way to tell them apart; this string is the first.
const BUILD = '2026-12-11-cookie-scope-cdp-allowlist';

// Dia Live Bridge — command channel.
// The extension long-polls the local bridge for commands and executes them against a
// live Dia tab through chrome.debugger (CDP 1.3). No launch flag, no restart.
//
// Commands: status, list_tabs, attach, detach, eval, cdp, navigate, snapshot,
//           click, click_text, fill, network, body, console, shot,
//           batch, wait_for, type, editor_set, press, reload_extension
//           act, find, scroll, drag, mouse  (real input; 2026-11-26)
//           claim, release  (work in our own tab, never Jay's; 2026-11-26)
//           env, pdf, cookies, storage, throttle, mock, inject, record
//             (proof kit, session and network control; 2026-11-26)
//
// Speed notes (2026-11-26): one command per action costs one round trip, and a
// call costs an agent seconds of its own time, not milliseconds of ours. So the
// steps of a job are collapsed into single commands: `batch` (many steps, one
// call), `wait_for` (event-driven instead of a blind sleep), `editor_set` (code
// straight into Monaco/CodeMirror), `type` (one instant Input.insertText instead
// of per-key events) and `press` (a shortcut instead of hunting a button).

import { batchRefusal, isWhatsAppUrl, needsWhatsAppPage } from './whatsapp-guard.js';
import { domActRefusal, domActBatchRefusal, isActablePage, SEND_LABEL, SEND_ICON } from './dom-act-guard.js';
import { collectBudgetMs, commandLimitMs, frozenTabRefusal, runWithLimit, scrollSteps, scrollWaitMs } from './run-limits.js';
import { isEmptyShell, isWebPage, pageKind, isClosableOrphan, sweepableEmpty, tidyDecision } from './page-kind.js';
import { loadClaimedWindows, planWindowReuse, releaseWindow } from './window-lease.js';
import { adoptUnattributed, forgetTab, recordOwner, tabsForRelease, unattributedFor } from './owners.js';
import { resolveCommandTab } from './command-tab.js';
import {
  cdpMethodRefusal,
  cookieDomainRefusal,
  cookieTabRefusal,
  cookieValuesForExport,
} from './cdp-guard.js';

const BRIDGE = 'http://127.0.0.1:9777';
// Our own pages, so a window holding one of them can be told from a person's window.
const OUR_ORIGIN = chrome.runtime.getURL('');
const SHELL_URL = chrome.runtime.getURL('shell.html');
// Local bridge secret: read from bridge-token.txt beside this file, which is gitignored
// and written by tools/rotate-token.py. A missing or empty file leaves the token blank and
// the bridge refuses every call, which is the safe way to be wrong. Read lazily on first
// use: a module service worker refuses top-level await, and Dia then will not start it.
let tokenP = null;
function bridgeToken() {
  return tokenP ??= fetch(chrome.runtime.getURL('bridge-token.txt'))
    .then((r) => r.text())
    .then((t) => t.trim())
    .catch(() => '');
}

// Which tabs hold a debugger right now (2 Dec 2026). It used to be one id, and `attach()` detached
// the previous tab before taking the next, so two sessions took turns and a command for one tab
// silently dropped the other's attachment. Chromium does not require that: its debugger registry
// matches a client on tab AND extension id (debugger_api.cc FindClientHost), so one extension may
// hold many tabs. `attachedTabId` is now only "the tab this command is for".
const attached = new Map();  // tabId -> true
let attachedTabId = null;
let lastTabId = null;        // the most recently attached, for a command that names no tab
// Which tab each agent last named on this worker (4 Dec 2026). `lastTabId` is the worker's, so a
// command with no tab resolved to whatever the *last* caller attached - agent A read the page agent
// B had just attached. An identified caller now resolves to its own tab, or to a refusal
// (extension/command-tab.js). Callers with no identity keep `lastTabId`, for the probes.
const lastTabFor = new Map();  // agent id -> tab id
let lastDialog = null;
let lastDrag = null;         // drag data captured from Input.dragIntercepted
// Tabs this extension opened. Driving a tab Jay opened himself is a different
// act: it moves under him and keystrokes land where he is typing. So the rules
// are his: work in our own tab, refuse his unless it is named (force), and only
// ever close what we opened.
const ownedTabs = new Set();
// Who may release which tab (4 Dec 2026, pagehands P1). 14 live servers shared the set above, so
// `release` closed every agent's tabs and nobody could safely call it. The set stays the UNION and
// stays the refusal's witness (`:855`); this map is only who-may-release. Deliberately not
// persisted: an agent id dies with its process, and a stale owner must never let a new process
// release a tab it never opened.
const owners = new Map();   // tabId -> agentId
// A worker restart wipes globals, so the list of tabs we opened lives in session
// storage too (1 Dec 2026: after a reload, close_tab refused our own tab).
// Windows this extension created (3 Dec 2026). A window whose last tab closes is supposed to
// go with it, and on this build it did not always: Jay found a pile of Dia windows, each with
// nothing in it, because a probe opened one per chat and only closed the tab. Remembering the
// window ids is what lets a later pass find them again after a worker restart.
const ownedWindows = new Set();
// Storage that survives a reload. `session` does not: measured 3 Dec 2026, after a
// reload_extension the extension had forgotten the window it made a minute earlier, so
// `tidy_windows` could no longer recognise it and the shell stayed on Jay's screen. Local
// storage persists; ids are verified before use, and a stale one is dropped.
const ownedReady = chrome.storage.local.get(['ownedTabs', 'ownedWindows'])
  .then(async (v) => {
    for (const id of (v && v.ownedTabs) || []) ownedTabs.add(id);
    // A stored window id is a claim only while one of its tabs is still ours (3 Dec 2026:
    // window 489959722 was listed as ours with four of Jay's tabs in it, so `new_window`
    // refused him a window and `tidy_windows` called his window ours). Dropping the id never
    // touches the screen - it only stops us claiming a window we no longer hold. It is also
    // what lets the orphan sweep see a shell Dia parked a start page in, since that sweep skips
    // any window still in `ownedWindows`.
    for (const id of await loadClaimedWindows(chrome, (v && v.ownedWindows) || [],
                                              (t) => ownedTabs.has(t))) ownedWindows.add(id);
    // Tab ids are reused across a browser restart, so a stored id that no longer exists must
    // be dropped too, or one of Jay's tabs can later wear it and count as ours.
    const live = new Set((await chrome.tabs.query({})).map((t) => t.id));
    for (const id of [...ownedTabs]) if (!live.has(id)) forgetTab(ownedTabs, owners, id);
    // Worker start adopts the tabs whose owner died with the previous worker (5 Dec 2026, Jay's
    // pick "Adopt at startup"). `owners` is deliberately not persisted, so after any restart
    // every tab a live process claimed before it is ours and owned by nobody: `release` by that
    // agent closes nothing and - before the report - said nothing, and the tabs piled up in the
    // shared window. Re-owning them under `recovered` is bookkeeping only: nothing is closed
    // here, the union is not touched, a tab with a live owner is attributed and left alone, and
    // only ids already in `ownedTabs` (tabs this extension opened) can be claimed. One pass per
    // worker start - this restore chain runs once at module load, never on a command. The legacy
    // release closes a recovered tab; an agent's plain release reports it and closes none, and
    // closes it only when the caller explicitly sends `includeRecovered` (5 Dec 2026, fix round 2).
    adoptUnattributed(ownedTabs, owners);
    saveOwned();   // a window or tab that closed while we were asleep is dropped from the list
  })
  .catch(() => {});
// The stored window ids are claims, and a claim is only true while the window still holds a tab
// of ours: Dia parks its start page in a window whose last tab closed, so the set keeps ids that
// stopped being leases. Asked at every place that decides something from it, with the load-time
// rule (5 Dec 2026). One line at the call site, so there is one rule and not four.
async function pruneStaleWindows() {
  await ownedReady;
  const plan = await planWindowReuse(chrome, [...ownedWindows], (id) => ownedTabs.has(id));
  for (const id of plan.drop) ownedWindows.delete(id);
  if (plan.drop.length) saveOwned();
  return plan;
}

function saveOwned() {
  chrome.storage.local
    .set({ ownedTabs: [...ownedTabs], ownedWindows: [...ownedWindows] })
    .catch(() => {});
}
const net = new Map();       // requestId -> record
const consoleLog = [];       // {level, text, ts, stack?}
const MAX_LOG = 500;
let mockRules = [];          // [{urlPattern, status, body, headers, contentType}]
let screencast = null;       // {frames: [{ts, data}], format, quality, maxWidth}
let videoActive = false;     // frames go to the offscreen muxer instead of the caller
let initScripts = [];        // ids from Page.addScriptToEvaluateOnNewDocument

async function post(path, payload) {
  return fetch(BRIDGE + path, {
    method: 'POST',
    headers: { 'content-type': 'application/json', 'x-bridge-token': await bridgeToken() },
    body: JSON.stringify(payload),
  }).catch(() => null);
}

// ---------- CDP send ----------
async function send(method, params = {}) {
  if (attachedTabId == null) throw new Error('not attached to a tab');
  return chrome.debugger.sendCommand({ tabId: attachedTabId }, method, params);
}

async function attach(tabId) {
  if (attached.has(tabId)) { lastTabId = tabId; attachedTabId = tabId; return { tabId, already: true }; }
  // A tab created a moment ago has no URL yet: chrome.tabs.create resolves
  // before the navigation commits, so asking too early reads url '' and looks
  // like an unattachable page (proved 2026-11-26, claim failed on it).
  let tab = await chrome.tabs.get(tabId).catch(() => null);
  if (!tab) throw new Error('no such tab: ' + tabId);
  const deadline = Date.now() + 3000;
  while (!tab.url && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 60));
    tab = await chrome.tabs.get(tabId).catch(() => null);
    if (!tab) throw new Error('no such tab: ' + tabId);
  }
  if (!/^(https?|file|about):/i.test(tab.url || '')) throw new Error('cannot attach to ' + (tab.url || 'unknown').slice(0, 40));
  try {
    await chrome.debugger.attach({ tabId }, '1.3');
  } catch (e) {
    const m = String((e && e.message) || e);
    // Dia runs more than one service worker for this extension, and `chrome.debugger`
    // attaches per tab for the whole extension, not per worker. So the second worker to
    // touch this tab is told "Another debugger is already attached" — by US. That used to
    // be thrown as "another extension's frame is in this tab", and a live lane on another
    // site (2 Dec 2026 08:01) gave up on a tab it could have driven. Adopt it instead: this
    // worker's own `attached` map still has to learn the tab, because the map is per worker.
    if (/Another debugger is already attached/i.test(m)) {
      attached.set(tabId, true);
      attachedTabId = tabId;
      lastTabId = tabId;
      return { tabId, url: tab.url, title: tab.title, adopted: true };
    }
    if (/different extension|another extension|target_closed/i.test(m)) {
      throw new Error(`cannot attach the debugger to tab ${tabId} (${m}). Another extension's frame or debugger is in this tab. ` +
        'Use the debugger-free tools instead: dom_read (text, controls, links), tab_go (navigate, reload, back), ' +
        'and dom_click / dom_fill on allowed sites.');
    }
    throw e;
  }
  attached.set(tabId, true);
  attachedTabId = tabId;
  lastTabId = tabId;
  await send('Runtime.enable');
  await send('Network.enable', { maxTotalBufferSize: 100000000, maxResourceBufferSize: 20000000 });
  await send('Page.enable');
  await send('Log.enable');
  await send('DOM.enable');
  return { tabId, url: tab.url, title: tab.title };
}

async function detachTab(tabId) {
  if (!attached.has(tabId)) return { tabId, detached: false };
  try { await chrome.debugger.detach({ tabId }); } catch (e) {}
  attached.delete(tabId);
  forgetLastTab(tabId);
  if (lastTabId === tabId) lastTabId = attached.keys().next().value ?? null;
  if (attachedTabId === tabId) attachedTabId = lastTabId;
  return { tabId, detached: true };
}

// A tab that is gone is nobody's last tab. Called wherever a tab stops being attached, so a reused
// tab id cannot inherit an agent's memory of the tab that had it before.
function forgetLastTab(tabId) {
  for (const [agent, tab] of lastTabFor) if (tab === tabId) lastTabFor.delete(agent);
}

async function detach() {
  const ids = [...attached.keys()];
  for (const id of ids) await detachTab(id);
  attachedTabId = null;
  return { detached: true, tabs: ids };
}

// ---------- event capture ----------
chrome.debugger.onEvent.addListener((source, method, params) => {
  if (!attached.has(source.tabId)) return;
  try {
    if (method === 'Network.requestWillBeSent') {
      const r = net.get(params.requestId) || { requestId: params.requestId };
      r.url = params.request.url;
      r.method = params.request.method;
      r.type = params.type;
      r.reqHeaders = params.request.headers;
      net.set(params.requestId, r);
    } else if (method === 'Network.responseReceived') {
      const r = net.get(params.requestId) || { requestId: params.requestId };
      r.status = params.response.status;
      r.statusText = params.response.statusText;
      r.mimeType = params.response.mimeType;
      r.respHeaders = params.response.headers;
      if (!r.url) r.url = params.response.url;
      net.set(params.requestId, r);
    } else if (method === 'Network.loadingFinished') {
      const r = net.get(params.requestId);
      if (r) { r.finished = true; r.encodedBytes = params.encodedDataLength; }
    } else if (method === 'Network.loadingFailed') {
      const r = net.get(params.requestId);
      if (r) { r.failed = params.errorText; }
    } else if (method === 'Runtime.consoleAPICalled') {
      const text = (params.args || [])
        .map((a) => (a.value !== undefined ? String(a.value) : (a.description || a.type)))
        .join(' ');
      // A console line without its stack is half a diagnostic: "TypeError" alone
      // never says which line threw. CDP hands the stack with the event, so it is
      // kept rather than fetched later (by then it is gone).
      const stack = (params.stackTrace && params.stackTrace.callFrames || [])
        .map((f) => `${f.functionName || '(anonymous)'} ${f.url}:${f.lineNumber + 1}:${f.columnNumber + 1}`);
      push({ level: params.type, text, ts: Date.now(), ...(stack.length ? { stack } : {}) });
    } else if (method === 'Log.entryAdded') {
      push({ level: params.entry.level || 'log', text: params.entry.text, url: params.entry.url, ts: Date.now() });
    } else if (method === 'Runtime.exceptionThrown') {
      const d = params.exceptionDetails;
      const desc = d.exception?.description || d.text || 'exception';
      push({
        level: 'error',
        text: desc.slice(0, 400),
        ts: Date.now(),
        url: d.url,
        line: d.lineNumber != null ? d.lineNumber + 1 : null,
        stack: (d.stackTrace?.callFrames || []).map((f) => `${f.functionName || '(anonymous)'} ${f.url}:${f.lineNumber + 1}:${f.columnNumber + 1}`),
      });
    } else if (method === 'Page.javascriptDialogOpening') {
      lastDialog = {
        type: params.type,
        message: params.message,
        defaultPrompt: params.defaultPrompt || '',
        url: params.url,
      };
    } else if (method === 'Input.dragIntercepted') {
      // HTML5 draggable elements never fire 'drop' from plain mouse events:
      // the browser hands the drag data here instead, and only we can finish it.
      lastDrag = params.data;
    } else if (method === 'Page.screencastFrame') {
      if (screencast) {
        screencast.frames.push({ ts: Date.now(), data: params.data, sessionId: params.sessionId });
        if (screencast.frames.length > (screencast.maxFrames || 600)) screencast.frames.shift();
      }
      // In video mode the frames are painted and recorded offscreen instead of
      // being handed back, so a long walk never piles up in the worker's memory.
      if (videoActive) {
        chrome.runtime.sendMessage({ target: 'offscreen', type: 'frame', data: params.data }).catch(() => {});
      }
      send('Page.screencastFrameAck', { sessionId: params.sessionId }).catch(() => {});
    } else if (method === 'Fetch.requestPaused') {
      handleIntercept(params).catch(() => {});
    }
  } catch (e) {}
});

// Mocking a response means holding the browser's request open until we answer it.
// Nothing else can bend the network from inside an extension: the request has to
// be paused at the browser, then either fulfilled with our own body or let through.
async function handleIntercept(p) {
  const rule = mockRules.find((r) => {
    if (!r.urlPattern) return false;
    if (r.urlPattern.startsWith('*') || r.urlPattern.includes('*')) {
      const rx = new RegExp('^' + r.urlPattern.split('*').map(escapeRx).join('.*') + '$');
      return rx.test(p.request.url);
    }
    return p.request.url.includes(r.urlPattern);
  });
  if (!rule) return send('Fetch.continueRequest', { requestId: p.requestId });
  const body = rule.body == null ? '' : String(rule.body);
  return send('Fetch.fulfillRequest', {
    requestId: p.requestId,
    responseCode: Number(rule.status || 200),
    responseHeaders: Object.entries(rule.headers || { 'content-type': rule.contentType || 'application/json' })
      .map(([name, value]) => ({ name, value: String(value) })),
    body: btoa(unescape(encodeURIComponent(body))),
  });
}

function escapeRx(s) { return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'); }

// chrome.runtime.sendMessage has no timeout: if the offscreen page is not
// listening the promise simply never settles, and a one-line command hangs the
// whole batch forever (proved 2026-11-26 on the first video attempt). Everything
// crossing to the muxer therefore races a deadline and reports a plain reason.
function toOffscreen(msg, ms = 5000) {
  return Promise.race([
    chrome.runtime.sendMessage(msg).catch((e) => ({ ok: false, error: 'offscreen unreachable: ' + ((e && e.message) || e) })),
    new Promise((r) => setTimeout(() => r({ ok: false, error: 'offscreen did not answer within ' + ms + 'ms' }), ms)),
  ]);
}

function push(entry) {
  consoleLog.push(entry);
  if (consoleLog.length > MAX_LOG) consoleLog.splice(0, consoleLog.length - MAX_LOG);
}

chrome.debugger.onDetach.addListener((source, reason) => {
  if (!attached.has(source.tabId)) return;
  attached.delete(source.tabId);
  forgetLastTab(source.tabId);
  if (lastTabId === source.tabId) lastTabId = attached.keys().next().value ?? null;
  if (attachedTabId === source.tabId) attachedTabId = lastTabId;
  post('/report', { stage: 'detached', reason });
});

chrome.tabs.onRemoved.addListener(async (tabId) => {
  await ownedReady; // a wake restore must not re-add a tab that just closed
  forgetTab(ownedTabs, owners, tabId);
  forgetLastTab(tabId);
  saveOwned();
});

// ---------- helpers ----------
async function evaluate(expression, awaitPromise = false) {
  const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise });
  if (r.exceptionDetails) {
    throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text || 'evaluate failed');
  }
  return r.result?.value;
}

async function summarizeA11y() {
  // Compact, agent-friendly element map: role + name + backendNodeId, no layout noise.
  const { nodes } = await send('Accessibility.getFullAXTree');
  return nodes
    .filter((n) => !n.ignored && n.role && n.name && n.name.value && n.backendDOMNodeId)
    .map((n) => ({ role: n.role.value, name: String(n.name.value).slice(0, 120), backendNodeId: n.backendDOMNodeId }))
    .slice(0, 400);
}

// ---------- element targeting with real input ----------
// `el.click()` and `querySelector` only reach the light DOM of the top document:
// a closed shadow root or an iframe is invisible to both. The accessibility tree
// is not — it lists the button inside a closed shadow root with its own
// backendNodeId (proved 2026-11-26 on tests/fixtures/gap-probe.html). So every
// action resolves its element through the AX tree or a node id, then sends real
// mouse input at its box, which is what opens hover menus and fires the events a
// framework is actually listening for.
//
// A ref is "e<backendNodeId>" — stable for the life of the document, so a
// snapshot taken once stays usable, and no registry can go stale.
const INTERACTIVE = /^(button|link|checkbox|radio|textbox|combobox|option|menuitem|menuitemcheckbox|menuitemradio|tab|switch|searchbox|spinbutton|slider)$/;

function refToBackendId(t) {
  if (t == null) return null;
  const s = String(t).trim();
  const m = /^e(\d+)$/.exec(s);
  if (m) return Number(m[1]);
  if (/^\d+$/.test(s)) return Number(s);
  return null;
}

async function axSearch(spec) {
  const { root } = await send('DOM.getDocument', { depth: 0 });
  const params = { nodeId: root.nodeId };
  if (spec.role) params.role = spec.role;
  const { nodes } = await send('Accessibility.queryAXTree', params);
  const list = (nodes || []).filter((n) => n.backendDOMNodeId && !n.ignored);
  const want = String(spec.name || spec.text || '').trim().toLowerCase();
  if (!want) {
    return list.find((n) => INTERACTIVE.test(String((n.role && n.role.value) || ''))) || list[0] || null;
  }
  let best = null, bestScore = -1;
  for (const n of list) {
    const nm = String((n.name && n.name.value) || '').trim().toLowerCase();
    let score = nm === want ? 3 : nm.startsWith(want) ? 2 : nm.includes(want) ? 1 : -1;
    if (score < 0) continue;
    if (INTERACTIVE.test(String((n.role && n.role.value) || ''))) score += 0.5;
    if (spec.role && String((n.role && n.role.value) || '') !== spec.role) continue;
    if (score > bestScore) { best = n; bestScore = score; }
  }
  return best;
}

async function resolveTarget(spec) {
  const direct = spec.backendNodeId || refToBackendId(spec.ref);
  if (direct) return { backendNodeId: direct, via: 'ref' };
  if (spec.selector) {
    const { root } = await send('DOM.getDocument', { depth: 0 });
    const { nodeId } = await send('DOM.querySelector', { nodeId: root.nodeId, selector: spec.selector });
    if (!nodeId) throw new Error('no element for selector: ' + spec.selector);
    const { node } = await send('DOM.describeNode', { nodeId });
    return { backendNodeId: node.backendNodeId, via: 'selector', tag: node.localName };
  }
  if (spec.role || spec.name || spec.text) {
    const hit = await axSearch(spec);
    if (!hit) throw new Error('no accessible element matched ' + JSON.stringify({ role: spec.role, name: spec.name || spec.text }));
    return {
      backendNodeId: hit.backendDOMNodeId, via: 'a11y',
      role: (hit.role && hit.role.value) || null, name: (hit.name && hit.name.value) || null,
    };
  }
  throw new Error('give ref, backendNodeId, selector, or role/name/text');
}

// Scroll it into view first: a box outside the viewport gives coordinates the
// mouse events land nowhere near.
async function boxOf(backendNodeId) {
  const { model } = await send('DOM.getBoxModel', { backendNodeId });
  const q = model.content;
  return {
    x: (q[0] + q[2] + q[4] + q[6]) / 4,
    y: (q[1] + q[3] + q[5] + q[7]) / 4,
    w: q[2] - q[0] || model.width,
    h: q[5] - q[1] || model.height,
  };
}

async function centreOf(backendNodeId) {
  await send('DOM.scrollIntoViewIfNeeded', { backendNodeId }).catch(() => {});
  return boxOf(backendNodeId);
}

// ---------- human pointer (26 Nov 2026) ----------
// One mouseMoved straight onto the target is the clearest machine tell there
// is: a real cursor travels a curve, speeds up through the middle and corrects
// at the end. `human:false` on any call restores the old single jump, so the
// difference can be shown rather than asserted.
let pointerAt = { x: 0, y: 0 };
const rand = (a, b) => a + Math.random() * (b - a);
const easeInOut = (t) => (t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2);

async function humanMove(x, y, { speed = 1 } = {}) {
  const sx = Number(pointerAt.x) || 0;
  const sy = Number(pointerAt.y) || 0;
  const dist = Math.hypot(x - sx, y - sy);
  if (dist < 2) {
    await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y, buttons: 0 });
    pointerAt = { x, y };
    return { steps: 0, dist: 0, ms: 0, straight: true };
  }
  // 12 to 25 points: fewer reads as a straight line, more costs time for nothing.
  const steps = Math.max(12, Math.min(25, Math.round(dist / 22)));
  // A control point off the straight line is what gives the path its bow.
  const bow = Math.min(90, Math.max(18, dist * 0.18));
  const cx = (sx + x) / 2 + rand(-bow, bow);
  const cy = (sy + y) / 2 + rand(-bow, bow);
  // 300 to 900 ms depending on distance, calmed by `speed`.
  const ms = Math.min(900, Math.max(300, dist * 1.6)) / Math.max(0.2, speed);
  const t0 = Date.now();
  for (let i = 1; i <= steps; i++) {
    const t = easeInOut(i / steps);
    const px = (1 - t) * (1 - t) * sx + 2 * (1 - t) * t * cx + t * t * x;
    const py = (1 - t) * (1 - t) * sy + 2 * (1 - t) * t * cy + t * t * y;
    const last = i === steps;
    await send('Input.dispatchMouseEvent', {
      type: 'mouseMoved',
      // The final point lands exactly on the target; the press has to be there.
      x: Math.round(last ? x : px + rand(-1.5, 1.5)),
      y: Math.round(last ? y : py + rand(-1.5, 1.5)),
      buttons: 0,
    });
    const want = (ms / steps) * i;
    const spent = Date.now() - t0;
    if (want > spent) await new Promise((r) => setTimeout(r, want - spent));
  }
  pointerAt = { x, y };
  return { steps, dist: Math.round(dist), ms: Date.now() - t0 };
}

async function mouseAt(x, y, { button = 'left', clicks = 1, hold = 0, human = true } = {}) {
  const mask = button === 'right' ? 2 : button === 'middle' ? 4 : 1;
  if (human) await humanMove(x, y);
  else await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y, buttons: 0 });
  // A short settle between arriving and pressing; a real hand is not instant.
  await new Promise((r) => setTimeout(r, Math.round(rand(35, 110))));
  for (let i = 1; i <= clicks; i++) {
    await send('Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button, buttons: mask, clickCount: i });
    if (hold) await new Promise((r) => setTimeout(r, hold));
    await send('Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button, buttons: 0, clickCount: i });
    if (i < clicks) await new Promise((r) => setTimeout(r, Math.round(rand(45, 120))));
  }
}

// A wheel is what a person actually scrolls with: small variable steps that
// build up, not a jump to a position. `window.scrollBy` leaves no wheel event
// at all, which is another tell on a page that listens for it.
async function humanWheel(px, { speed = 1 } = {}) {
  const total = Math.abs(px);
  const dir = px < 0 ? -1 : 1;
  const t0 = Date.now();
  let moved = 0;
  let steps = 0;
  while (moved < total && steps < 14) {
    // 90 to 180 px per notch, plus a little drift, tapering as it settles.
    const left = total - moved;
    const notch = Math.max(40, Math.min(180, Math.round(rand(90, 180) * Math.min(1, left / 300))));
    await send('Input.dispatchMouseEvent', {
      type: 'mouseWheel',
      x: Math.round(pointerAt.x) || 400,
      y: Math.round(pointerAt.y) || 300,
      deltaX: 0,
      deltaY: dir * notch,
      buttons: 0,
    });
    moved += notch;
    steps += 1;
    await new Promise((r) => setTimeout(r, Math.round(rand(55, 190) / Math.max(0.2, speed))));
  }
  return { steps, scrolledPx: moved, ms: Date.now() - t0 };
}

async function callOnNode(backendNodeId, fn, args = []) {
  const { object } = await send('DOM.resolveNode', { backendNodeId });
  if (!object || !object.objectId) throw new Error('element is not in the DOM any more');
  const r = await send('Runtime.callFunctionOn', {
    objectId: object.objectId,
    functionDeclaration: fn,
    arguments: args.map((v) => ({ value: v })),
    returnByValue: true,
  });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || 'element call failed');
  return r.result?.value;
}

async function perform(how, target, cmd) {
  const node = target.backendNodeId;
  if (how === 'focus') {
    return { how, focused: await callOnNode(node, 'function(){this.focus();return document.activeElement===this}', []) };
  }
  if (how === 'scroll') {
    await send('DOM.scrollIntoViewIfNeeded', { backendNodeId: node });
    return { how, scrolled: true };
  }
  if (how === 'select') {
    const picked = await callOnNode(node, `function(v){
      // An <option> is not the control: "choose Gamma" can legitimately resolve
      // to the option itself, and setting selectedIndex on it throws. Climb to
      // the owning <select> instead of failing (proved live 2026-11-26).
      var sel = this.tagName==='SELECT' ? this : (this.closest ? this.closest('select') : null);
      if(!sel) throw new Error('not a <select>: '+this.tagName);
      var opts=[...sel.options],want=String(v).trim().toLowerCase();
      var i=opts.findIndex(function(o){return o.value.toLowerCase()===want||(o.label||o.text||'').trim().toLowerCase()===want;});
      if(i<0)i=opts.findIndex(function(o){return (o.label||o.text||'').trim().toLowerCase().includes(want);});
      if(i<0)throw new Error('no option '+JSON.stringify(v)+' (has: '+opts.map(function(o){return o.value;}).join(', ')+')');
      sel.selectedIndex=i;
      sel.dispatchEvent(new Event('input',{bubbles:true}));
      sel.dispatchEvent(new Event('change',{bubbles:true}));
      return {value:sel.value,label:opts[i].label||opts[i].text};
    }`, [cmd.value != null ? cmd.value : cmd.label]);
    return { how, ...picked };
  }
  if (how === 'check' || how === 'uncheck') {
    const want = how === 'check';
    const state = await callOnNode(node, 'function(){return {checked:this.checked===true,type:this.type||this.tagName}}', []);
    if (!('type' in state)) throw new Error('not a checkbox or radio: ' + state.type);
    if (state.checked === want) return { how, changed: false, checked: state.checked };
    const b = await centreOf(node);
    await mouseAt(b.x, b.y);
    const after = await callOnNode(node, 'function(){return this.checked===true}', []);
    return { how, changed: after === want, checked: after };
  }
  const b = await centreOf(node);
  if (b.w <= 0 || b.h <= 0) {
    // Zero-size (hidden or clipped): real mouse input has nowhere to land, so
    // fall back to a synthetic click and say so rather than claim success.
    const ok = await callOnNode(node, 'function(){this.click();return true}', []);
    return { how, via: 'dom-fallback', clicked: ok, reason: 'zero-size box' };
  }
  if (how === 'hover') {
    await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: b.x, y: b.y, buttons: 0 });
    return { how, via: 'mouse', x: Math.round(b.x), y: Math.round(b.y) };
  }
  if (how === 'drag') throw new Error('drag needs from and to, not a single target');
  await mouseAt(b.x, b.y, {
    button: how === 'rightclick' ? 'right' : 'left',
    clicks: how === 'dblclick' ? 2 : 1,
  });
  return { how, via: 'mouse', x: Math.round(b.x), y: Math.round(b.y) };
}

// ---------- command dispatch ----------
// Commands that own their own tab handling; everything else that names a tabId
// is attached first (see run()). `create_tab` belongs here because it *makes* a tab: it names
// none, and requiring one first is circular (6 Dec 2026 - `new_page` could not open a page for
// an identified caller). It never touches an existing tab, so the refusal for a tab we did not
// open is untouched.
const TAB_AGNOSTIC = new Set([
  'status', 'list_tabs', 'claim', 'release', 'attach', 'detach', 'new_window',
  'list_windows', 'close_window', 'ensure_window', 'tidy_windows', 'create_tab',
  'close_tab', 'activate_tab', 'reload_extension', 'dom_read', 'dom_open_chat',
  'dom_click', 'dom_fill', 'dom_key', 'dom_scroll', 'dom_collect', 'dom_search', 'dom_type',
  'dom_send', 'tab_go',
]);

// The page check every WhatsApp-only tool runs first (28 Nov 2026): the send selector
// matches any page with a Send button, so an unasked tab would get a real message.
async function requireWhatsApp(type, tabId) {
  if (tabId == null) throw new Error(`${type} needs tabId`);
  const tab = await chrome.tabs.get(tabId);
  if (!isWhatsAppUrl(tab && tab.url)) {
    throw new Error(`${type} is for web.whatsapp.com only; tab ${tabId} is on ` +
      `${(tab && tab.url) || 'an unknown page'}. Nothing was typed or sent.`);
  }
}

// A number from a caller, clamped; a missing or non-numeric value is the default.
function num(v, dflt, lo, hi) {
  const n = Number(v);
  return Math.max(lo, Math.min(hi, v == null || !Number.isFinite(n) ? dflt : n));
}

// Load dom-page.js into the tab's isolated world (once per document; a second load just
// redefines it) and call one of its functions (4 Dec 2026).
async function inPage(tabId, fn, opts) {
  await chrome.scripting.executeScript({ target: { tabId }, files: ['dom-page.js'] });
  const [res] = await chrome.scripting.executeScript({
    target: { tabId },
    args: [fn, opts],
    func: (name, o) => globalThis.__diaDom[name](o),
  });
  return res ? res.result : null;
}

async function requireWebPage(type, tabId) {
  const tab = await chrome.tabs.get(tabId);
  if (!isActablePage(tab && tab.url)) {
    throw new Error(`${type} reads web pages only; tab ${tabId} is on ${(tab && tab.url) || 'an unknown page'}.`);
  }
}

async function run(cmd) {
  // One command, one tab. Dia can hold two service-worker instances at once, each
  // with its own `attachedTabId` (measured 2026-11-27: one held a closed tab, the
  // other the live one), so a bare command failed about half the time with
  // "No tab with given id 489952354". A caller that names a tabId is now attached
  // to that tab here, on whichever instance answered, and the command just works.
  if (cmd.tabId != null && !TAB_AGNOSTIC.has(cmd.type) && !attached.has(cmd.tabId)) {
    await attach(cmd.tabId);
  }
  // A command that names a tab is that tab's command; one that does not is the caller's own last
  // tab, never another agent's - or a refusal when it has none (extension/command-tab.js).
  const pick = resolveCommandTab({
    tabId: cmd.tabId,
    agent: cmd.agent,
    tabAgnostic: TAB_AGNOSTIC.has(cmd.type),
    lastForAgent: lastTabFor,
    isAttached: (id) => attached.has(id),
    legacyLast: lastTabId,
  });
  if (pick.record) lastTabFor.set(pick.record, pick.tabId);
  attachedTabId = pick.tabId;
  if (pick.refusal) throw new Error(pick.refusal);
  switch (cmd.type) {
    case 'status':
      // `browser` is diagnostics only. It used to be described as how a Dia-only rule stays
      // Dia-only; measured 3 Dec 2026, Dia reports a stock Chrome UA (UA-CH brand `Chromium`),
      // so `browser` can never be 'dia' there and no guard may depend on it. The evidence for
      // a start-page shell is the URL (page-kind.js; measured 3 Dec 2026).
      return { build: BUILD, attachedTabId, attached: [...attached.keys()],
               browser: /\bDia\//i.test(navigator.userAgent || '') ? 'dia' : 'chromium',
               network: net.size, console: consoleLog.length,
               // Lifecycle, so a reload that loses the poller can be read instead of guessed:
               // how long THIS worker has been alive, what last woke it, and which alarms the
               // browser still holds. Diagnostic only (row 16, 4 Dec 2026).
               workerStartedAt: WORKER_STARTED_AT,
               workerUptimeMs: Date.now() - WORKER_STARTED_AT,
               wakeReason, wakingSince, polling, heartbeat: heartbeat != null,
               alarms: await chrome.alarms.getAll().then(
                 (list) => (list || []).map((a) => ({
                   name: a.name, scheduledTime: a.scheduledTime, periodInMinutes: a.periodInMinutes ?? null,
                 }))).catch(() => null) };

    case 'list_tabs': {
      const tabs = await chrome.tabs.query({});
      return tabs
        .filter((t) => /^(https?|file):/i.test(t.url || ''))
        .map((t) => ({ tabId: t.id, title: t.title, url: t.url, active: t.active, windowId: t.windowId, ours: ownedTabs.has(t.id) }));
    }

    // Open a tab of our own and attach to it in one step.
    case 'claim': {
      // Background by default: an agent never takes the owner's screen unless asked.
      const tab = await chrome.tabs.create({
        url: cmd.url || SHELL_URL,
        active: cmd.active === true,
        ...(cmd.windowId != null ? { windowId: cmd.windowId } : {}),
      });
      ownedTabs.add(tab.id); saveOwned();
      recordOwner(owners, tab.id, cmd.agent);
      // A window has to be born with a tab, so `ensure_window` leaves an about:blank in it.
      // That placeholder would keep the window alive after the real chat's tab closes, which
      // is the same empty-window problem one layer down. Drop it now that a real tab is here.
      if (cmd.windowId != null) {
        const sibs = await chrome.tabs.query({ windowId: cmd.windowId }).catch(() => []);
        for (const s of sibs) {
          if (s.id !== tab.id && ownedTabs.has(s.id) && isEmptyShell(s.url, OUR_ORIGIN)) {
            forgetTab(ownedTabs, owners, s.id);
            try { await chrome.tabs.remove(s.id); } catch (e) {}
          }
        }
        saveOwned();
      }
      const r = await attach(tab.id);
      // The tab this caller claimed is therefore its last named tab (4 Dec 2026): an unnamed
      // command from the same agent resolves to it, and never to another agent's tab.
      if (cmd.agent) lastTabFor.set(cmd.agent, tab.id);
      // The window is a lease, not a home (3 Dec 2026, H31): Dia parks a start page in a
      // window whose last tab closes rather than closing it, so the caller is told which
      // window it borrowed and can give it back in `release`.
      return { ...r, tabId: tab.id, windowId: tab.windowId, ours: true };
    }

    // The one window our chats live in: reuse the window we already made, or make it once.
    // A window per chat is what produced 32 empty Dia windows on Jay's Mac (3 Dec 2026); the
    // measurement that made a window look necessary only needs the tab to be front *once*
    // (`probe_parallel_tabs.py`: a tab shown once keeps running in the background).
    case 'ensure_window': {
      const plan = await pruneStaleWindows();
      if (plan.reuse != null) return { windowId: plan.reuse, reused: true };
      const win = await chrome.windows.create({
        url: cmd.url || SHELL_URL,
        focused: false,
        width: 1100,
        height: 800,
      });
      ownedWindows.add(win.id);
      const tab = (win.tabs && win.tabs[0]) || null;
      if (tab) ownedTabs.add(tab.id);
      if (tab) recordOwner(owners, tab.id, cmd.agent);
      saveOwned();
      return { windowId: win.id, reused: false, tabId: tab ? tab.id : null };
    }

    // A window of our own, for the parallel-tab measurement (2 Dec 2026). Dia freezes every tab
    // that is not in front of its own window, so the number of windows is the number of chats
    // that can really run at once. Created unfocused by default: Jay's screen is his.
    //
    // REFUSED SINCE 3 DEC 2026 unless forced. `ensure_window` is the command agents call; this
    // one exists for the measurement and for a deliberate second window. On 3 Dec a probe called
    // it once per chat and left 32 empty windows on Jay's Mac. A rule in a doc did not stop that;
    // the tool refusing does. force:true is for `probe_window_cap.py`'s control and for a
    // measurement Jay has asked for — never for a normal session.
    case 'new_window': {
      const plan = await pruneStaleWindows();
      if (plan.kept.length >= 1 && cmd.force !== true) {
        return {
          refused: true,
          reason: 'we already own a window (' + plan.kept.join(',') + ')',
          fix: 'call ensure_window and claim a tab into it; pass force:true only for a ' +
               'measurement Jay asked for',
          windows: plan.kept,
        };
      }
      const win = await chrome.windows.create({
        url: cmd.url || SHELL_URL,
        focused: cmd.focus === true,
        width: cmd.width || 900,
        height: cmd.height || 600,
      });
      const tab = (win.tabs && win.tabs[0]) || null;
      ownedWindows.add(win.id);
      if (tab) ownedTabs.add(tab.id);
      saveOwned();
      return { windowId: win.id, tabId: tab ? tab.id : null, url: (tab && tab.url) || cmd.url };
    }

    // Close the windows we made that hold nothing but an empty page. Called when a session
    // closes its last chat, so a crashed or interrupted run cannot leave a shell behind.
    // Refuses to touch a window holding any tab of Jay's by construction: it only looks at
    // windows in ownedWindows, and the decision (page-kind.js `sweepableEmpty`) keeps `his`
    // non-empty for any tab that is neither ours nor Dia's parked start page.
    //
    // The start page is the whole of 4 Dec 2026 (P9): Dia parks one - a tab id we never created
    // - in a window whose last tab closes, so the old test ("every tab is in ownedTabs") refused
    // the window for ever, and the orphan sweep below skipped it because it was still claimed.
    case 'tidy_windows': {
      await pruneStaleWindows();
      const closed = [];
      for (const wid of [...ownedWindows]) {
        try {
          const win = await chrome.windows.get(wid, { populate: true });
          const tabs = win.tabs || [];
          const { his, empty } = sweepableEmpty(tabs, (id) => ownedTabs.has(id), OUR_ORIGIN);
          if (his.length === 0 && empty) {
            for (const t of tabs) forgetTab(ownedTabs, owners, t.id);
            ownedWindows.delete(wid);
            saveOwned();
            await chrome.windows.remove(wid);
            closed.push(wid);
          }
        } catch (e) {
          ownedWindows.delete(wid);
          saveOwned();
        }
      }
      // Windows nobody remembers making, holding one tab that is not a real page: the shell a
      // crashed or pre-reload run leaves. Reported always; closed only on `orphans:true`, never
      // when it is the window in front, and only on positive evidence: a page THIS extension
      // serves (`shell.html`), or a `chrome://start-page/<guid>` shell, which is a Chromium
      // fork's own URL and one plain Chrome cannot display. about:blank and a New Tab are
      // reported and left alone: in any browser those can be a window a person just opened.
      // The URL is the evidence; `browser` below is reported for diagnostics only, because Dia
      // reports a stock Chrome UA (page-kind.js; measured 3 Dec 2026).
      const browser = /\bDia\//i.test(navigator.userAgent || '') ? 'dia' : 'chromium';
      const orphans = [];
      for (const w of await chrome.windows.getAll({ populate: true })) {
        if (ownedWindows.has(w.id)) continue;
        const tabs = w.tabs || [];
        if (tabs.length !== 1) continue;
        const u = tabs[0].url || '';
        if (isWebPage(u)) continue;
        orphans.push({ windowId: w.id, tabId: tabs[0].id, url: u, focused: !!w.focused,
                       kind: pageKind(u, OUR_ORIGIN), closable: isClosableOrphan(u, OUR_ORIGIN, browser) });
      }
      if (cmd.orphans === true) {
        for (const o of orphans) {
          if (o.focused || !o.closable) continue;
          try {
            // Re-read immediately before removing: the sweep's list can be seconds old, and a
            // tab opened or a focus change in that gap must not cost Jay a window.
            const again = await chrome.windows.get(o.windowId, { populate: true });
            const now = again.tabs || [];
            if ((now[0] && (now[0].url || '')) !== o.url) continue;
            if (!tidyDecision({ focused: !!again.focused, tabCount: now.length, url: o.url }, OUR_ORIGIN, browser)) continue;
            forgetTab(ownedTabs, owners, o.tabId);
            saveOwned();
            await chrome.windows.remove(o.windowId);
            closed.push(o.windowId);
          } catch (e) {}
        }
      }
      const wins = await chrome.windows.getAll({});
      return { closed: closed, ownedWindows: [...ownedWindows], windows: wins.length,
               orphans: orphans };
    }

    // Every window, with what is in it and whether it is ours. Read-only.
    case 'list_windows': {
      await pruneStaleWindows();
      const wins = await chrome.windows.getAll({ populate: true });
      return wins.map((w) => {
        const tabs = (w.tabs || []).map((t) => ({
          tabId: t.id, url: t.url || '', ours: ownedTabs.has(t.id),
        }));
        return {
          windowId: w.id,
          focused: !!w.focused,
          tabCount: tabs.length,
          ours: ownedWindows.has(w.id),
          emptyOfHis: tabs.every((t) => t.ours),
          tabs: tabs,
        };
      });
    }

    // Close one window, and only if every tab in it is ours (or it is empty). A window that
    // holds even one tab of Jay's is refused, not emptied: his work is not a side effect of
    // our clean-up.
    case 'close_window': {
      await ownedReady;
      const win = await chrome.windows.get(cmd.windowId, { populate: true });
      const his = (win.tabs || []).filter((t) => !ownedTabs.has(t.id));
      if (his.length && cmd.force !== true) {
        return { closed: false, why: 'that window holds ' + his.length + ' of his tabs',
                 windowId: cmd.windowId, keptTabs: his.map((t) => t.id) };
      }
      for (const t of win.tabs || []) forgetTab(ownedTabs, owners, t.id);
      ownedWindows.delete(cmd.windowId);
      saveOwned();
      await chrome.windows.remove(cmd.windowId);
      return { closed: true, windowId: cmd.windowId };
    }

    // Close every tab we opened (never one of his) and detach. With `windowId`, also give
    // back the window `claim` leased (3 Dec 2026, H31): Dia parks a start page in a window
    // whose last tab closes rather than closing it, and that window is then neither all ours
    // (the tidy sweep refuses it) nor provably ours (the orphan sweep cannot tell). It is
    // removed only when every tab left in it is ours, a page this extension serves, or Dia's
    // parked start page; one tab of his and it is refused, never emptied.
    //
    // THE CLAIM IS NOT DROPPED ON EVERY PATH (P7, 4 Dec 2026). It used to be, and that was right
    // on 3 Dec when one session owned the window: a refused window must stop being ours so
    // `tidy_windows`' orphan sweep can see it, instead of skipping it as still claimed. P5 gave
    // every page hand ONE shared window, so a refusal now has two causes: another agent's tab in
    // it (the window is still in service - keep the claim, or the next `ensure_window` opens a
    // second window, measured) or Jay's page / a leftover start page (give it up). `releaseWindow`
    // makes that split; this comment records it so the next reader does not restore the old line.
    case 'release': {
      const closed = [];
      // Only the tabs this caller owns (pagehands P1): a release by one agent used to close all
      // 14 servers' tabs. No agent at all keeps the legacy path, for the probes. `releaseWindow`
      // keeps its own arguments and its own guard.
      // `cmd.includeRecovered` is the one way an identified caller closes a tab a worker-start
      // adoption re-owned (5 Dec 2026, fix round 2, finding 2): opted in by name, never implied,
      // and it still never reaches another live agent's tab - `tabsForRelease` filters by owner.
      for (const id of tabsForRelease(ownedTabs, owners, cmd.agent, cmd.includeRecovered === true)) {
        try { if (attachedTabId === id) await detach(); await chrome.tabs.remove(id); closed.push(id); }
        catch (e) {}
        forgetTab(ownedTabs, owners, id);
      }
      // Tabs that are ours but have no owner: a reload empties `owners` while the union is
      // restored, so a caller believes it cleaned up while two tabs stay open (measured 4 Dec,
      // run 1 of logs/read-race-ext-live.log). Reported, never closed: another agent's tab is
      // attributed, and an id in this list is the caller's to close by name.
      const unattributed = unattributedFor(ownedTabs, owners, cmd.agent);
      saveOwned();
      if (attachedTabId != null) await detach();
      if (cmd.windowId == null) return { closed, unattributed };
      const lease = await releaseWindow(chrome, cmd.windowId, {
        ownedTabs, ownedWindows, owners, ourOrigin: OUR_ORIGIN, agent: cmd.agent,
      });
      saveOwned();
      return { closed, unattributed, ...lease };
    }

    case 'attach': {
      let tabId = cmd.tabId;
      if (!tabId) {
        const tabs = (await chrome.tabs.query({}))
          .filter((t) => /^(https?|file):/i.test(t.url || '') && ownedTabs.has(t.id));
        if (!tabs.length) throw new Error('no tab of our own is open — use claim, or attach with a tabId and force:true');
        tabId = tabs[tabs.length - 1].id;
      }
      if (!ownedTabs.has(tabId) && cmd.force !== true) {
        const t = await chrome.tabs.get(tabId).catch(() => null);
        throw new Error('refusing to drive a tab we did not open: ' + JSON.stringify((t && (t.title || t.url)) || tabId) + ' — pass force:true only once Jay has named this tab');
      }
      net.clear();
      consoleLog.length = 0;
      lastDialog = null;
      const attachedNow = await attach(tabId);
      if (cmd.agent) lastTabFor.set(cmd.agent, tabId);
      return attachedNow;
    }

    case 'create_tab': {
      await ownedReady;
      // A private tab belongs in our window, not Jay's: `chrome.tabs.create` with no windowId
      // lands in whatever window he is looking at, and `active:true` moves his selection even
      // when the window is not raised. Measured 3 Dec 2026 while checking parallel use — the
      // MCP server's `new_page` went through here with active:true.
      let windowId = cmd.windowId;
      if (windowId == null) {
        for (const id of [...ownedWindows]) {
          const w = await chrome.windows.get(id).catch(() => null);
          if (w) { windowId = id; break; }
          ownedWindows.delete(id);
        }
        if (windowId == null) {
          const win = await chrome.windows.create({ url: SHELL_URL, focused: false,
                                                    width: 1100, height: 800 });
          ownedWindows.add(win.id);
          windowId = win.id;
          const placeholder = (win.tabs && win.tabs[0]) || null;
          if (placeholder) ownedTabs.add(placeholder.id);
        }
        saveOwned();
      }
      const tab = await chrome.tabs.create({
        url: cmd.url, active: cmd.active === true, windowId,
      });
      ownedTabs.add(tab.id); saveOwned();
      // The tab is the caller's own (6 Dec 2026): owned, so its release can close it, and its
      // last named tab, so its next unnamed command is this one - the same rule `claim` follows.
      // A created tab with no owner is unattributed and no identified release closes it. This is
      // bookkeeping only: `create_tab` never names or drives an existing tab.
      recordOwner(owners, tab.id, cmd.agent);
      if (cmd.agent) lastTabFor.set(cmd.agent, tab.id);
      // Drop the about:blank a fresh window is born with, so it cannot keep the window alive.
      const sibs = await chrome.tabs.query({ windowId }).catch(() => []);
      for (const s of sibs) {
        if (s.id !== tab.id && ownedTabs.has(s.id) && isEmptyShell(s.url, OUR_ORIGIN)) {
          forgetTab(ownedTabs, owners, s.id);
          try { await chrome.tabs.remove(s.id); } catch (e) {}
        }
      }
      saveOwned();
      return { tabId: tab.id, url: tab.url || cmd.url, title: tab.title || '', ours: true,
               windowId };
    }

    case 'close_tab': {
      if (!ownedTabs.has(cmd.tabId) && cmd.force !== true) {
        const t = await chrome.tabs.get(cmd.tabId).catch(() => null);
        throw new Error('refusing to close a tab we did not open: ' + JSON.stringify((t && (t.title || t.url)) || cmd.tabId) + ' — pass force:true only once Jay has named this tab');
      }
      // Read the window BEFORE the tab goes. The first version of this read it afterwards,
      // `chrome.tabs.get` threw on the id it had just removed, and the cleanup silently did
      // nothing — which is how 32 empty Dia windows survived their tabs (3 Dec 2026).
      const before = await chrome.tabs.get(cmd.tabId).catch(() => null);
      const wid = before ? before.windowId : null;
      let lastOfOurs = false;
      if (wid != null && ownedWindows.has(wid)) {
        const win = await chrome.windows.get(wid, { populate: true }).catch(() => ({ tabs: [] }));
        lastOfOurs = ((win.tabs || []).filter((t) => t.id !== cmd.tabId)).length === 0;
      }
      if (lastOfOurs) {
        // Dia answers a closed last tab by putting a start page in the window instead of
        // closing it, so the window has to be removed while it is still empty.
        ownedWindows.delete(wid);
        forgetTab(ownedTabs, owners, cmd.tabId);
        saveOwned();
        await detachTab(cmd.tabId);
        await chrome.windows.remove(wid);
        return { closed: cmd.tabId, windowClosed: wid };
      }
      await chrome.tabs.remove(cmd.tabId);
      forgetTab(ownedTabs, owners, cmd.tabId); saveOwned();
      await detachTab(cmd.tabId);
      return { closed: cmd.tabId };
    }

    // Navigate, reload, back or forward without the debugger, so it works when another
    // extension's frame vetoes chrome.debugger. Only on tabs we opened unless force.
    case 'tab_go': {
      await ownedReady;
      const tabId = cmd.tabId;
      if (tabId == null) throw new Error('tab_go needs tabId');
      if (!ownedTabs.has(tabId) && cmd.force !== true) {
        throw new Error('refusing to move a tab we did not open; pass force:true only once the owner named this tab');
      }
      const before = await chrome.tabs.get(tabId);
      if (cmd.url) {
        let u;
        try { u = new URL(cmd.url); } catch (e) { throw new Error('tab_go url is not a valid URL'); }
        if (u.protocol !== 'https:' && u.protocol !== 'http:') throw new Error('tab_go opens only http and https pages');
        await chrome.tabs.update(tabId, { url: u.href });
      }
      else if (cmd.action === 'reload') await chrome.tabs.reload(tabId, { bypassCache: !!cmd.hard });
      else if (cmd.action === 'back') await chrome.tabs.goBack(tabId);
      else if (cmd.action === 'forward') await chrome.tabs.goForward(tabId);
      else throw new Error('tab_go needs url, or action reload | back | forward');
      // Wait for the load to finish (default 15 s, wait:0 returns at once) so the next read
      // sees the new page. A tab can still say "complete" for the old page for a moment, so
      // first wait (up to 2 s) for it to start loading or change URL.
      const waitS = Math.max(0, Math.min(30, Number.isFinite(Number(cmd.wait)) ? Number(cmd.wait) : 15));
      const until = Date.now() + waitS * 1000;
      const startBy = Date.now() + Math.min(2000, waitS * 1000);
      let tab = await chrome.tabs.get(tabId);
      let left = tab.status === 'loading' || tab.url !== before.url;
      while (!left && Date.now() < startBy) {
        await new Promise((r) => setTimeout(r, 100));
        tab = await chrome.tabs.get(tabId);
        left = tab.status === 'loading' || tab.url !== before.url;
      }
      while (tab.status !== 'complete' && Date.now() < until) {
        await new Promise((r) => setTimeout(r, 200));
        tab = await chrome.tabs.get(tabId);
      }
      // A fast or cached load can finish before the first check, so `left` stays false:
      // report it rather than calling a finished load a failure.
      return { tabId, url: tab.url, title: tab.title, loaded: tab.status === 'complete', sawNavigation: left };
    }

    case 'activate_tab': {
      const tab = await chrome.tabs.get(cmd.tabId);
      await chrome.tabs.update(cmd.tabId, { active: true });
      // Raising the window takes the owner's screen; only when the caller asks for it.
      if (cmd.focus === true && tab.windowId != null) await chrome.windows.update(tab.windowId, { focused: true });
      return { tabId: cmd.tabId, url: tab.url, title: tab.title };
    }

    case 'dialog': {
      await send('Page.handleJavaScriptDialog', {
        accept: cmd.accept !== false,
        ...(cmd.promptText != null ? { promptText: cmd.promptText } : {}),
      });
      lastDialog = null;
      return { handled: true };
    }

    case 'last_dialog':
      return { dialog: lastDialog };

    case 'detach':
      return cmd.tabId != null ? detachTab(cmd.tabId) : detach();

    case 'eval':
      // Await promises by default: `fetch(...).then(...)` otherwise serialises as
      // {} and looks like an empty result rather than a result not yet arrived.
      return { value: await evaluate(cmd.expression, cmd.awaitPromise !== false) };

    case 'cdp': {
      const refusal = cdpMethodRefusal(cmd.method);
      if (refusal) throw new Error(refusal);
      return { result: await send(cmd.method, cmd.params || {}) };
    }

    case 'upload_file': {
      if (!Array.isArray(cmd.files) || !cmd.files.length) throw new Error('upload_file needs files');
      if (cmd.backendNodeId == null || !Number.isFinite(Number(cmd.backendNodeId))) {
        throw new Error('upload_file needs backendNodeId');
      }
      const backendNodeId = Number(cmd.backendNodeId);
      const files = cmd.files.map((f) => String(f));
      await send('DOM.setFileInputFiles', { files, backendNodeId });
      return { uploaded: true, files: files.length, backendNodeId };
    }

    case 'navigate': {
      const r = await send('Page.navigate', { url: cmd.url });
      return { frameId: r.frameId, errorText: r.errorText || null };
    }

    case 'snapshot': {
      const els = await summarizeA11y();
      const max = Math.max(1, Number(cmd.max || 400));
      const out = els.slice(0, max).map((e) => ({
        ref: 'e' + e.backendNodeId, role: e.role, name: e.name,
      }));
      return { count: els.length, shown: out.length, truncated: els.length > out.length, elements: out };
    }

    // One command for every kind of interaction: click, dblclick, rightclick,
    // hover, focus, scroll-to, select, check, uncheck — by ref, selector, or the
    // accessible role and name the snapshot just showed you.
    case 'act': {
      const how = String(cmd.how || 'click');
      const target = await resolveTarget(cmd);
      const r = await perform(how, target, cmd);
      return { ...r, target };
    }

    // Look an element up without acting on it, so a caller can decide first.
    case 'find': {
      const hit = await axSearch(cmd);
      if (!hit) return { found: false };
      return {
        found: true,
        ref: 'e' + hit.backendDOMNodeId,
        role: (hit.role && hit.role.value) || null,
        name: (hit.name && hit.name.value) || null,
      };
    }

    case 'scroll': {
      if (cmd.ref || cmd.selector || cmd.name) {
        const t = await resolveTarget(cmd);
        await send('DOM.scrollIntoViewIfNeeded', { backendNodeId: t.backendNodeId });
        return { scrolled: 'to-element', ref: 'e' + t.backendNodeId };
      }
      const dir = String(cmd.direction || 'down');
      const px = Math.max(50, Number(cmd.px || 600));
      // down/up go through real wheel events; top/bottom stay absolute jumps
      // because those are deliberate, rare and a person does them by dragging
      // the bar, not by wheeling for ten seconds.
      if (dir === 'down' || dir === 'up') {
        const human = cmd.human !== false;
        if (human) {
          const w = await humanWheel(dir === 'down' ? px : -px, { speed: Number(cmd.speed || 1) });
          await new Promise((r) => setTimeout(r, Math.round(rand(220, 700))));
          const pos = await evaluate('({y: Math.round(window.scrollY), max: Math.round(document.body.scrollHeight - innerHeight)})');
          return { direction: dir, ...pos, wheel: w };
        }
        await evaluate(`window.scrollBy(0, ${dir === 'down' ? 1 : -1} * ${px})`);
        const pos = await evaluate('({y: Math.round(window.scrollY), max: Math.round(document.body.scrollHeight - innerHeight)})');
        return { direction: dir, ...pos, wheel: { human: false } };
      }
      const expr = dir === 'top' ? 'window.scrollTo(0,0)'
        : 'window.scrollTo(0,document.body.scrollHeight)';
      await evaluate(expr);
      const pos = await evaluate('({y: Math.round(window.scrollY), max: Math.round(document.body.scrollHeight - innerHeight)})');
      return { direction: dir, ...pos };
    }

    case 'drag': {
      const from = await resolveTarget(cmd.from || { ref: cmd.fromRef });
      const to = await resolveTarget(cmd.to || { ref: cmd.toRef });
      // Scroll the SOURCE into view, then take both boxes without scrolling
      // again — scrolling to the destination after measuring the source is how
      // a drag silently lands on nothing (proved 2026-11-26).
      await send('DOM.scrollIntoViewIfNeeded', { backendNodeId: from.backendNodeId }).catch(() => {});
      const a = await boxOf(from.backendNodeId);
      const b = await boxOf(to.backendNodeId);
      const vp = await evaluate('({w: innerWidth, h: innerHeight})');
      const inView = b.x >= 0 && b.y >= 0 && b.x <= vp.w && b.y <= vp.h;

      // HTML5 drag-and-drop needs the browser's own drag layer. With drags
      // intercepted the browser reports the drag data, and the drop is ours to
      // dispatch; without interception only plain mouse-mail UI moves.
      if (cmd.html5 || cmd.mode === 'html5') {
        lastDrag = null;
        await send('Input.setInterceptDrags', { enabled: true });
        try {
          await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: a.x, y: a.y, buttons: 0 });
          await send('Input.dispatchMouseEvent', { type: 'mousePressed', x: a.x, y: a.y, button: 'left', buttons: 1, clickCount: 1 });
          await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: a.x + 8, y: a.y + 8, button: 'left', buttons: 1 });
          const deadline = Date.now() + 1500;
          while (!lastDrag && Date.now() < deadline) await new Promise((r) => setTimeout(r, 40));
          if (!lastDrag) throw new Error('the browser reported no drag — element may not be draggable');
          const data = lastDrag;
          const over = { x: b.x, y: b.y, data, modifiers: 0 };
          await send('Input.dispatchDragEvent', { type: 'dragEnter', ...over });
          await send('Input.dispatchDragEvent', { type: 'dragOver', ...over });
          await send('Input.dispatchDragEvent', { type: 'drop', ...over });
          await send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: b.x, y: b.y, button: 'left', buttons: 0, clickCount: 1 });
          return { dragged: true, mode: 'html5', items: data.items?.length ?? null, to: [Math.round(b.x), Math.round(b.y)], toInViewport: inView };
        } finally {
          await send('Input.setInterceptDrags', { enabled: false }).catch(() => {});
        }
      }

      await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: a.x, y: a.y, buttons: 0 });
      await send('Input.dispatchMouseEvent', { type: 'mousePressed', x: a.x, y: a.y, button: 'left', buttons: 1, clickCount: 1 });
      const steps = 12;
      for (let i = 1; i <= steps; i++) {
        const x = a.x + ((b.x - a.x) * i) / steps;
        const y = a.y + ((b.y - a.y) * i) / steps;
        await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y, button: 'left', buttons: 1 });
        await new Promise((r) => setTimeout(r, 16));
      }
      await send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: b.x, y: b.y, button: 'left', buttons: 0, clickCount: 1 });
      return {
        dragged: true,
        from: [Math.round(a.x), Math.round(a.y)],
        to: [Math.round(b.x), Math.round(b.y)],
        toInViewport: inView,
        ...(inView ? {} : { warning: 'drop point is outside the viewport; scroll both into view first' }),
      };
    }

    // Raw pointer, for canvases and anything with no DOM node to name.
    case 'mouse': {
      const x = Number(cmd.x), y = Number(cmd.y);
      if (!Number.isFinite(x) || !Number.isFinite(y)) throw new Error('mouse needs numeric x and y');
      // Bug fixed 2026-11-26, found on the pointer fixture: this read `cmd.type`,
      // but the bridge always puts the command name ("mouse") in cmd.type, so
      // 'move'/'down'/'up' were unreachable and a bare move silently CLICKED.
      // The verb now comes from `action` (or the older `click` field).
      const type = String(cmd.action || cmd.click || 'click').toLowerCase();
      if (type === 'move') {
        // A bare move is still a move: the old single mouseMoved is what made
        // the pointer teleport when a caller only wanted to hover something.
        if (cmd.human === false) { await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y, buttons: 0 }); return { moved: [x, y], human: false, clicks: 0 }; }
        const m = await humanMove(x, y, { speed: Number(cmd.speed || 1) });
        return { moved: [x, y], human: true, clicks: 0, ...m };
      }
      if (type === 'down') { await send('Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button: 'left', buttons: 1, clickCount: 1 }); return { down: [x, y], clicks: 0 }; }
      if (type === 'up') { await send('Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button: 'left', buttons: 0, clickCount: 1 }); return { up: [x, y], clicks: 0 }; }
      await mouseAt(x, y, {
        button: type === 'right' ? 'right' : type === 'middle' ? 'middle' : 'left',
        clicks: Number(cmd.clicks || 1),
        hold: Number(cmd.hold || 0),
        human: cmd.human !== false,
      });
      return { clicked: [x, y], button: type === 'right' ? 'right' : type === 'middle' ? 'middle' : 'left' };
    }


    // Back-compat: the older command names keep working, now with real mouse
    // input instead of el.click(), so hover-dependent UI and shadow DOM behave.
    case 'click': {
      const target = await resolveTarget({ selector: cmd.selector, ref: cmd.ref, name: cmd.name, role: cmd.role });
      const r = await perform(cmd.how || 'click', target, cmd);
      return { clicked: r, target };
    }

    case 'click_text': {
      const target = await resolveTarget({ text: cmd.text });
      const r = await perform('click', target, cmd);
      return { clicked: r, target };
    }

    // A <select> is not an input: calling an input's value setter on one throws
    // "Illegal invocation" (proved 2026-11-26), so it takes its own path.
    case 'fill': {
      if (!cmd.selector && !cmd.ref) throw new Error('fill needs selector or ref');
      const target = await resolveTarget({ selector: cmd.selector, ref: cmd.ref });
      const isSelect = await callOnNode(target.backendNodeId, 'function(){return this.tagName==="SELECT"}', []);
      if (isSelect) {
        const r = await perform('select', target, cmd);
        return { value: r.value, how: 'select', label: r.label };
      }
      const val = cmd.value == null ? '' : String(cmd.value);
      const out = await callOnNode(target.backendNodeId, `function(v){
        this.focus();
        var proto=this.tagName==='TEXTAREA'?window.HTMLTextAreaElement.prototype:window.HTMLInputElement.prototype;
        var setter=Object.getOwnPropertyDescriptor(proto,'value').set;
        setter.call(this,v);
        this.dispatchEvent(new Event('input',{bubbles:true}));
        this.dispatchEvent(new Event('change',{bubbles:true}));
        return this.value;
      }`, [val]);
      return { value: out };
    }

    case 'network': {
      const limit = cmd.limit || 50;
      const rows = [...net.values()]
        .filter((r) => (cmd.filter ? (r.url || '').includes(cmd.filter) : true))
        .filter((r) => (cmd.failedOnly ? !!r.failed : true))
        .slice(-limit)
        .map((r) => ({
          requestId: r.requestId, method: r.method, status: r.status, statusText: r.statusText,
          type: r.type, mimeType: r.mimeType, bytes: r.encodedBytes, failed: r.failed || null,
          url: (r.url || '').slice(0, 300),
          // Headers are where the useful facts are: which cookie was sent, where a
          // redirect pointed, whether the reply was cached. Off by default because
          // they are large and often carry a bearer token.
          ...(cmd.headers ? { requestHeaders: r.reqHeaders || {}, responseHeaders: r.respHeaders || {} } : {}),
        }));
      return { count: rows.length, requests: rows };
    }

    case 'body': {
      const r = await send('Network.getResponseBody', { requestId: cmd.requestId });
      const raw = r.base64Encoded ? atob(r.body) : r.body;
      const max = cmd.max || 4000;
      return { base64Encoded: !!r.base64Encoded, length: raw.length, body: raw.slice(0, max) };
    }

    // Console with the things that make an error actionable: level filter, the
    // throwing frame, and an explicit clear instead of guessing at the buffer.
    case 'console': {
      if (cmd.clear) { consoleLog.length = 0; return { cleared: true }; }
      let rows = consoleLog.slice();
      if (cmd.level) {
        const want = Array.isArray(cmd.level) ? cmd.level : String(cmd.level).split(',');
        rows = rows.filter((e) => want.includes(e.level));
      }
      if (cmd.grep) rows = rows.filter((e) => (e.text || '').includes(cmd.grep));
      return { total: consoleLog.length, entries: rows.slice(-(cmd.limit || 100)) };
    }

    // ---------- proof kit ----------
    // A viewport and a colour scheme you can set are what turn "check it in dark
    // mode at 600px" from a manual routine into one call. Every one of these is
    // emulation: it changes what the page believes, never Jay's real window.
    case 'env': {
      const out = {};
      if (cmd.reset) {
        await send('Emulation.clearDeviceMetricsOverride');
        await send('Emulation.setEmulatedMedia', { features: [] });
        return { reset: true };
      }
      if (cmd.width || cmd.height) {
        await send('Emulation.setDeviceMetricsOverride', {
          width: Number(cmd.width || 390),
          height: Number(cmd.height || 844),
          deviceScaleFactor: Number(cmd.dpr || 1),
          mobile: !!cmd.mobile,
        });
        // A page without a viewport meta tag ignores `mobile` and lays out at the
        // default 980px, so report what it actually became rather than the ask.
        out.viewport = await evaluate('({w: innerWidth, h: innerHeight, dpr: devicePixelRatio, ua: /Mobile/.test(navigator.userAgent)})');
      }
      const features = [];
      if (cmd.scheme) features.push({ name: 'prefers-color-scheme', value: cmd.scheme });
      if (cmd.reducedMotion) features.push({ name: 'prefers-reduced-motion', value: cmd.reducedMotion === 'reduce' ? 'reduce' : 'no-preference' });
      if (cmd.forcedColors) features.push({ name: 'forced-colors', value: cmd.forcedColors });
      if (features.length) await send('Emulation.setEmulatedMedia', { features });
      if (cmd.scheme || cmd.reducedMotion || cmd.forcedColors) {
        out.media = await evaluate(`({
          dark: matchMedia('(prefers-color-scheme: dark)').matches,
          reduce: matchMedia('(prefers-reduced-motion: reduce)').matches,
          forced: matchMedia('(forced-colors: active)').matches
        })`);
      }
      return out;
    }

    case 'pdf': {
      const r = await send('Page.printToPDF', {
        printBackground: cmd.background !== false,
        landscape: !!cmd.landscape,
        paperWidth: Number(cmd.paperWidth || 8.27),
        paperHeight: Number(cmd.paperHeight || 11.69),
      });
      return { base64: r.data, bytes: Math.round((r.data || '').length * 0.75) };
    }

    // ---------- session and network control ----------
    case 'cookies': {
      if (attachedTabId == null) throw new Error('not attached to a tab');
      const tab = await chrome.tabs.get(attachedTabId);
      const tabRefusal = cookieTabRefusal(tab && tab.url);
      if (tabRefusal) throw new Error(tabRefusal);

      const action = cmd.action || 'get';
      if (action === 'get') {
        const r = await send('Network.getCookies', { urls: [tab.url] });
        const list = (r.cookies || []).filter((c) =>
          (cmd.domain ? (c.domain || '').includes(cmd.domain) : true) &&
          (cmd.name ? c.name === cmd.name : true));
        return {
          count: list.length,
          cookies: list.map((c) => ({
            name: c.name, domain: c.domain, path: c.path, httpOnly: c.httpOnly,
            secure: c.secure, expires: c.expires, size: (c.value || '').length,
          })),
          ...(cmd.values ? { values: cookieValuesForExport(list) } : {}),
        };
      }
      if (action === 'set') {
        if (!cmd.name || !cmd.domain) throw new Error('cookies set needs name and domain');
        const domainRefusal = cookieDomainRefusal(tab.url, cmd.domain);
        if (domainRefusal) throw new Error(domainRefusal);
        const r = await send('Network.setCookie', {
          name: cmd.name, value: cmd.value == null ? '' : String(cmd.value), domain: cmd.domain,
          path: cmd.path || '/', secure: !!cmd.secure, httpOnly: !!cmd.httpOnly,
          ...(cmd.expires ? { expires: Number(cmd.expires) } : {}),
        });
        return { saved: r.success !== false, name: cmd.name, domain: cmd.domain };
      }
      if (action === 'clear') {
        const r = await send('Network.getCookies', { urls: [tab.url] });
        const list = r.cookies || [];
        for (const c of list) {
          await send('Network.deleteCookies', {
            name: c.name,
            ...(c.domain ? { domain: c.domain } : { url: tab.url }),
            ...(c.path ? { path: c.path } : {}),
          });
        }
        return { cleared: true, count: list.length };
      }
      throw new Error('cookies action must be get, set or clear');
    }

    case 'storage': {
      const area = String(cmd.area || 'local');
      const action = cmd.action || 'get';
      if (area !== 'local' && area !== 'session') throw new Error('storage area is local or session');
      if (action === 'get') {
        const val = await evaluate(`(function(){
          var a=${area === 'local' ? 'localStorage' : 'sessionStorage'};
          if(${JSON.stringify(cmd.key || null)}==null){
            var o={};for(var i=0;i<a.length;i++){var k=a.key(i);o[k]=a.getItem(k);}return {keys:Object.keys(o),items:o};
          }
          return {key:${JSON.stringify(cmd.key || '')},value:a.getItem(${JSON.stringify(cmd.key || '')})};
        })()`);
        return { area, ...val };
      }
      if (action === 'set') {
        if (!cmd.key) throw new Error('storage set needs key');
        await evaluate(`(function(){
          var a=${area === 'local' ? 'localStorage' : 'sessionStorage'};
          a.setItem(${JSON.stringify(cmd.key)}, ${JSON.stringify(cmd.value == null ? '' : String(cmd.value))});
          return true;
        })()`);
        return { area, key: cmd.key, saved: true };
      }
      if (action === 'clear') {
        await evaluate(`(function(){var a=${area === 'local' ? 'localStorage' : 'sessionStorage'};a.clear();return true;})()`);
        return { area, cleared: true };
      }
      throw new Error('storage action must be get, set or clear');
    }

    case 'throttle': {
      if (cmd.reset) {
        await send('Network.emulateNetworkConditions', { offline: false, latency: 0, downloadThroughput: -1, uploadThroughput: -1 });
        return { reset: true };
      }
      const kbps = (k) => (k == null || Number(k) < 0 ? -1 : Math.round(Number(k) * 1024 / 8));
      await send('Network.emulateNetworkConditions', {
        offline: !!cmd.offline,
        latency: Number(cmd.latency || 0),
        downloadThroughput: kbps(cmd.downloadKbps),
        uploadThroughput: kbps(cmd.uploadKbps),
      });
      return { offline: !!cmd.offline, latency: Number(cmd.latency || 0), downloadKbps: cmd.downloadKbps ?? 'unlimited' };
    }

    // Serve our own reply instead of the real one, so a broken API is testable
    // without unplugging anything. Rules are matched against the request URL.
    case 'mock': {
      if (cmd.clear || (Array.isArray(cmd.rules) && !cmd.rules.length)) {
        mockRules = [];
        await send('Fetch.disable').catch(() => {});
        return { cleared: true, rules: 0 };
      }
      mockRules = (cmd.rules || []).map((r) => ({
        urlPattern: r.urlPattern || r.url || r.contains,
        status: r.status || 200,
        body: r.body,
        contentType: r.contentType || 'application/json',
        headers: r.headers,
      }));
      await send('Fetch.enable', { patterns: [{ urlPattern: '*' }] });
      return { rules: mockRules.length, patterns: mockRules.map((r) => r.urlPattern) };
    }

    // A script that runs before any page script on every load — the only way to
    // stub something the page reads at parse time.
    case 'inject': {
      if (cmd.clear) {
        for (const id of initScripts) await send('Page.removeScriptToEvaluateOnNewDocument', { identifier: id }).catch(() => {});
        initScripts = [];
        return { cleared: true };
      }
      if (!cmd.code) throw new Error('inject needs code');
      const r = await send('Page.addScriptToEvaluateOnNewDocument', { source: String(cmd.code) });
      initScripts.push(r.identifier);
      if (cmd.run) await evaluate(String(cmd.code));
      return { installed: initScripts.length, identifier: r.identifier, ranNow: !!cmd.run };
    }

    // Page recording, two ways. `mode:"frames"` (default) hands the caller the
    // raw frames with timestamps. `mode:"video"` paints them onto an offscreen
    // canvas and records that, so the caller gets a real .webm — the only route
    // on a machine with no ffmpeg.
    case 'record': {
      const action = cmd.action || 'start';
      const mode = cmd.mode === 'video' ? 'video' : 'frames';

      if (action === 'start') {
        // Emulation changes settle a frame later, so the viewport is read after a
        // short pause — otherwise a just-reset page still reports the old size and
        // the video comes back with the wrong aspect (proved 2026-11-26: 1948px).
        await new Promise((r) => setTimeout(r, 120));
        const vp = await evaluate('({w: innerWidth, h: innerHeight})').catch(() => ({ w: 1280, h: 800 }));
        screencast = {
          frames: [],
          format: cmd.format || 'jpeg',
          quality: Math.min(100, Math.max(1, Number(cmd.quality || 70))),
          maxWidth: Number(cmd.maxWidth || 960),
          maxFrames: Number(cmd.maxFrames || 600),
          startedAt: Date.now(),
        };
        if (mode === 'video') {
          if (!(await chrome.offscreen.hasDocument().catch(() => false))) {
            await chrome.offscreen.createDocument({
              url: 'offscreen.html',
              reasons: ['BLOBS'],
              justification: 'paint screencast frames onto a canvas and record them as video',
            });
          }
          const width = Number(cmd.width || Math.min(1280, vp.w));
          const height = Number(cmd.height || Math.min(1400, Math.round((width * vp.h) / Math.max(1, vp.w))));
          const started = await toOffscreen({
            target: 'offscreen', type: 'start', width, height,
            fps: Number(cmd.fps || 12), bitrate: Number(cmd.bitrate || 2500000),
          }, 6000);
          if (!started || !started.started) {
            throw new Error('the offscreen recorder did not start: ' + ((started && (started.error || JSON.stringify(started))) || 'no answer'));
          }
          videoActive = true;
          await send('Page.startScreencast', { format: 'jpeg', quality: screencast.quality, maxWidth: Math.max(width, 640), everyNthFrame: 1 });
          return { recording: true, mode, ...started, viewport: vp };
        }
        await send('Page.startScreencast', { format: screencast.format, quality: screencast.quality, maxWidth: screencast.maxWidth, everyNthFrame: 1 });
        await send('Page.enable');
        return { recording: true, mode, format: screencast.format, maxFrames: screencast.maxFrames };
      }

      if (action === 'stop') {
        if (mode === 'video' || videoActive) {
          videoActive = false;
          await send('Page.stopScreencast').catch(() => {});
          const out = await toOffscreen({ target: 'offscreen', type: 'stop' }, 20000);
          await chrome.offscreen.closeDocument().catch(() => {});
          screencast = null;
          if (!out || !out.base64) throw new Error('the recorder produced no video — the page never painted: ' + ((out && JSON.stringify(out)) || 'no answer'));
          return { recording: false, mode: 'video', mime: out.mime, bytes: out.bytes, frames: out.frames, durationMs: out.durationMs, base64: out.base64 };
        }
        if (!screencast) return { recording: false, frames: [] };
        await send('Page.stopScreencast').catch(() => {});
        const out = { recording: false, mode: 'frames', durationMs: Date.now() - screencast.startedAt, count: screencast.frames.length, frames: screencast.frames };
        if (cmd.keep) { screencast.frames = []; return out; }
        screencast = null;
        return out;
      }

      if (action === 'status') {
        if (videoActive) return { recording: true, mode: 'video', ...(await toOffscreen({ target: 'offscreen', type: 'status' }, 3000)) };
        return { recording: !!screencast, mode, frames: screencast ? screencast.frames.length : 0 };
      }
      throw new Error('record action must be start, stop or status');
    }

    case 'shot': {
      const params = { format: cmd.format || 'png' };
      if (cmd.quality && params.format !== 'png') params.quality = Math.max(1, Math.min(100, cmd.quality));
      // Retina pages come back huge (2916x1658 here). A scale below 1 shrinks the
      // image before it is base64'd, which is what actually costs an agent its time.
      const scale = Number(cmd.scale || 1);
      if (scale !== 1) {
        const vp = await evaluate('({w: window.innerWidth, h: window.innerHeight})');
        params.clip = { x: 0, y: 0, width: vp.w, height: vp.h, scale };
      }
      const r = await send('Page.captureScreenshot', params);
      return { format: params.format, scale, base64: r.data };
    }

    // Many steps, one round trip. Stops on the first failure unless stopOnError:false.
    case 'batch': {
      const list = Array.isArray(cmd.cmds) ? cmd.cmds : [];
      if (!list.length) throw new Error('batch needs cmds: []');
      const refusal = batchRefusal(list) || domActBatchRefusal(list);
      if (refusal) throw new Error(refusal);
      const steps = [];
      for (const c of list) {
        const t0 = Date.now();
        const step = { type: c.type };
        try { step.result = await run(c); step.ok = true; }
        catch (e) { step.ok = false; step.error = String((e && e.message) || e); }
        step.ms = Date.now() - t0;
        steps.push(step);
        if (!step.ok && cmd.stopOnError !== false) break;
      }
      return { steps, totalMs: steps.reduce((n, s) => n + s.ms, 0) };
    }

    // Event-driven wait, so callers never sleep blindly: returns the moment the
    // element exists or the page text appears, with the text already in hand.
    // Read-only page reads without the debugger. Chrome refuses chrome.debugger
    // for a whole tab once another extension's frame is in it (a password
    // manager's autofill frame, for one): "target_closed", then "Cannot access
    // a chrome-extension:// URL of different extension" (proved on
    // web.whatsapp.com 2026-11-27). chrome.scripting is not blocked by that
    // frame. Host access is only what manifest host_permissions lists. Nothing
    // here types or sends (Jay's approval, 28 Nov 2026).
    case 'dom_read': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error('dom_read needs tabId');
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [cmd.mode || 'text', cmd.selector || null, Math.min(cmd.maxChars || 8000, 100000), !!cmd.scrollTopFirst, cmd.waitMs || 1500],
        func: async (mode, selector, maxChars, scrollTopFirst, waitMs) => {
          const msgs = () => [...document.querySelectorAll('#main [data-pre-plain-text]')];
          if (scrollTopFirst) {
            const first = msgs()[0];
            let el = first ? first.parentElement : null;
            while (el && !(el.scrollHeight > el.clientHeight + 10 && /auto|scroll/.test(getComputedStyle(el).overflowY))) el = el.parentElement;
            if (el) { el.scrollTop = 0; await new Promise((r) => setTimeout(r, waitMs)); }
          }
          if (mode === 'wa_messages') {
            return msgs().slice(-200).map((m) => ({ meta: m.getAttribute('data-pre-plain-text'), text: (m.innerText || '').slice(0, 4000) }));
          }
          if (mode === 'wa_chats') {
            const pane = document.querySelector('#pane-side');
            return pane ? [...pane.querySelectorAll('span[title]')].map((e) => e.getAttribute('title')).filter(Boolean) : [];
          }
          if (mode === 'links') {
            // Read-only: every link with its text and target, for picking one by href.
            return [...document.querySelectorAll('a[href]')].map((a) => ({
              text: (a.innerText || a.getAttribute('aria-label') || '').replace(/\s+/g, ' ').trim().slice(0, 60),
              href: a.getAttribute('href') })).filter((l) => l.href && !l.href.startsWith('javascript:'));
          }
          if (mode === 'buttons') {
            // Read-only: every visible clickable with its label, so a caller can find a menu
            // item or an icon button by name before acting (4 Dec 2026).
            const sel = 'button,a[href],[role=button],[role=menuitem],[role=menuitemradio],[role=menuitemcheckbox],[role=tab],[role=option],[role=link],li[tabindex],[aria-haspopup]';
            return [...document.querySelectorAll(sel)].filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; })
              .map((e, i) => ({ i, tag: e.tagName, role: e.getAttribute('role'),
                label: (e.getAttribute('aria-label') || e.innerText || e.getAttribute('title') || '').replace(/\s+/g, ' ').trim().slice(0, 80),
                icon: e.getAttribute('data-icon') || (e.querySelector('[data-icon]') || { getAttribute: () => null }).getAttribute('data-icon'),
                expanded: e.getAttribute('aria-expanded') })).slice(0, 400);
          }
          if (mode === 'controls') {
            // Read-only: every visible switch, checkbox and select-like control with its state
            // and the text of the row it sits in, so a caller can pick one by id or selector.
            const sel = '[role=switch],[role=checkbox],input[type=checkbox],[role=combobox],select,[role=option],input:not([type=checkbox]):not([type=hidden]),textarea';
            return [...document.querySelectorAll(sel)].filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; })
              .map((e, i) => {
                let row = e.parentElement;
                for (let k = 0; k < 6 && row && (row.innerText || '').trim().length < 12; k++) row = row.parentElement;
                return { i, tag: e.tagName, role: e.getAttribute('role'), id: e.id || null, name: e.getAttribute('name'),
                  ariaLabel: e.getAttribute('aria-label'),
                  state: e.getAttribute('aria-checked') ?? e.getAttribute('data-state') ?? (e.checked === undefined ? null : e.checked),
                  value: (e.value ?? e.innerText ?? '').toString().slice(0, 60),
                  row: (row ? row.innerText : '').replace(/\s+/g, ' ').trim().slice(0, 140) };
              });
          }
          const root = selector ? document.querySelector(selector) : document.body;
          return root ? (root.innerText || '').slice(0, maxChars) : null;
        },
      });
      return { tabId, mode: cmd.mode || 'text', result: res ? res.result : null };
    }

    // Search, type and send without the debugger. Same reason as dom_read: a
    // foreign extension frame in the tab vetoes chrome.debugger for the whole
    // tab. Sending is behind confirm:true on purpose, so a caller cannot send
    // by accident while composing.
    case 'dom_search': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null || !cmd.text) throw new Error('dom_search needs tabId and text');
      await requireWhatsApp('dom_search', tabId);
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [String(cmd.text)],
        func: (text) => {
          const inp = document.querySelector('input[aria-label="Search or start a new chat"]');
          if (!inp) return { searched: false, why: 'no search box' };
          inp.focus();
          const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set;
          setter.call(inp, text);
          inp.dispatchEvent(new Event('input', { bubbles: true }));
          const pane = document.querySelector('#pane-side');
          return { searched: true, shown: pane ? pane.innerText.slice(0, 400) : '' };
        },
      });
      return { tabId, ...(res ? res.result : { searched: false }) };
    }

    case 'dom_type': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error('dom_type needs tabId');
      await requireWhatsApp('dom_type', tabId);
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [cmd.text == null ? '' : String(cmd.text)],
        func: (text) => {
          const box = document.querySelector('#main footer div[contenteditable="true"]')
            || document.querySelector('div[contenteditable="true"][data-tab]');
          if (!box) return { typed: false, why: 'no composer on screen' };
          box.focus();
          const sel = window.getSelection();
          const range = document.createRange();
          range.selectNodeContents(box);
          sel.removeAllRanges();
          sel.addRange(range);
          document.execCommand('delete');
          const ok = document.execCommand('insertText', false, text);
          return { typed: true, inserted: ok, now: (box.innerText || '').slice(0, 200) };
        },
      });
      return { tabId, ...(res ? res.result : { typed: false }) };
    }

    case 'dom_send': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error('dom_send needs tabId');
      await requireWhatsApp('dom_send', tabId);
      if (cmd.confirm !== true) return { tabId, sent: false, why: 'needs confirm:true — composing is not sending' };
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        func: () => {
          const btn = document.querySelector('#main footer button[aria-label="Send"]')
            || document.querySelector('#main footer span[data-icon="send"]')?.closest('button')
            || document.querySelector('button[aria-label*="Send"]');
          if (!btn) return { sent: false, why: 'no send button on screen' };
          const r = btn.getBoundingClientRect();
          const o = { bubbles: true, cancelable: true, view: window,
                      clientX: Math.round(r.left + r.width / 2), clientY: Math.round(r.top + r.height / 2) };
          for (const t of ['pointerover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
            const Ev = t.startsWith('pointer') ? PointerEvent : MouseEvent;
            btn.dispatchEvent(new Ev(t, o));
          }
          return { sent: true };
        },
      });
      return { tabId, ...(res ? res.result : { sent: false }) };
    }

    // Open one WhatsApp chat by its exact list title. Only shows the chat;
    // never focuses the message box and never types.
    case 'dom_open_chat': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null || !cmd.title) throw new Error('dom_open_chat needs tabId and title');
      const tab = await chrome.tabs.get(tabId);
      if (!/^https:\/\/web\.whatsapp\.com\//.test(tab.url || '')) throw new Error('dom_open_chat is for web.whatsapp.com only');
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [cmd.title],
        func: (title) => {
          const pane = document.querySelector('#pane-side');
          if (!pane) return { opened: false, why: 'chat list not loaded' };
          const span = [...pane.querySelectorAll('span[title]')].find((e) => e.getAttribute('title') === title);
          if (!span) return { opened: false, why: 'no chat with that exact title in the loaded list' };
          // This WhatsApp build exposes no role=listitem/role=row on the chat rows (measured 28 Nov:
          // rows 0 while the pane text listed every chat), so a closest() on those roles falls back to
          // the bare span and the click lands nowhere. Climb by geometry instead, then send the full
          // pointer sequence, which is what the row handler actually listens for.
          let row = span;
          for (let el = span; el && el !== pane; el = el.parentElement) {
            const r = el.getBoundingClientRect();
            if (r.height >= 30 && r.height <= 140 && r.width >= 200) { row = el; break; }
          }
          const box = row.getBoundingClientRect();
          const opts = { bubbles: true, cancelable: true, view: window,
                         clientX: Math.round(box.left + box.width / 2), clientY: Math.round(box.top + box.height / 2) };
          for (const t of ['pointerover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
            const Ev = t.startsWith('pointer') ? PointerEvent : MouseEvent;
            row.dispatchEvent(new Ev(t, opts));
          }
          return { opened: true, tag: row.tagName, h: Math.round(box.height), w: Math.round(box.width) };
        },
      });
      return { tabId, ...(res ? res.result : { opened: false }) };
    }

    // Act without the debugger, on any web page (1 Dec 2026; every site since 4 Dec 2026).
    // A foreign extension frame vetoes chrome.debugger for a whole tab, but not
    // chrome.scripting, so dom-act-guard.js is what stands between these and a wrong tab
    // (ours, or named by the owner with force:true), and dom-page.js refuses a send without
    // confirm:true. Target: a CSS selector, or the visible text / aria-label of a control.
    case 'dom_click':
    case 'dom_fill':
    case 'dom_key': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error(`${cmd.type} needs tabId`);
      const tab = await chrome.tabs.get(tabId);
      // Ours means this agent's own tab when the caller says who it is (pagehands, 4 Dec 2026).
      const ours = cmd.agent ? owners.get(tabId) === cmd.agent : ownedTabs.has(tabId);
      const refusal = domActRefusal(cmd.type, tab && tab.url, { ours, force: cmd.force === true });
      if (refusal) throw new Error(refusal);
      if (cmd.type === 'dom_key' && !cmd.key) throw new Error('dom_key needs key');
      if (cmd.type !== 'dom_key' && !cmd.selector && cmd.text == null) throw new Error(`${cmd.type} needs selector or text`);
      const how = cmd.how || 'click';
      if (!['click', 'dblclick', 'rightclick', 'hover', 'focus'].includes(how)) throw new Error(`dom_click how must be click, dblclick, rightclick, hover or focus, not ${how}`);
      const result = await inPage(tabId, 'act', {
        type: cmd.type, selector: cmd.selector || null, text: cmd.text == null ? null : String(cmd.text),
        value: cmd.value == null ? null : String(cmd.value), origin: new URL(tab.url).origin,
        pressOnly: cmd.press === 'down', commit: cmd.commit === true, how,
        nth: Number.isInteger(cmd.nth) ? cmd.nth : null, within: cmd.within || null, contains: cmd.contains === true,
        key: cmd.key == null ? null : String(cmd.key), mods: Number(cmd.mods) || 0, confirm: cmd.confirm === true,
        sendLabel: SEND_LABEL.source, sendIcon: SEND_ICON.source,
      });
      return { tabId, type: cmd.type, ...(result || { done: false }) };
    }

    // Scroll without the debugger, step by step, on the scroller around `selector` (or the page).
    // A read, not an act: it moves the view and changes nothing (4 Dec 2026).
    case 'dom_scroll': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error('dom_scroll needs tabId');
      await requireWebPage('dom_scroll', tabId);
      const dir = cmd.direction || 'down';
      if (!['up', 'down', 'top', 'bottom'].includes(dir)) throw new Error('dom_scroll direction must be up, down, top or bottom');
      const result = await inPage(tabId, 'scroll', { selector: cmd.selector || null, dir, px: num(cmd.px, 0, 0, 100000),
        steps: scrollSteps(cmd), waitMs: scrollWaitMs(cmd) });
      return { tabId, ...(result || { scrolled: false }) };
    }

    // Read a long, virtualised list in full: scroll step by step and keep every row seen, in
    // page order (4 Dec 2026). WhatsApp keeps only a window of messages in the page, so a jump
    // to the top leaves gaps; this walks it. Read-only. Call again to continue: the scroll
    // position stays where it stopped, and `complete` says whether the end was reached.
    case 'dom_collect': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null || !cmd.selector) throw new Error('dom_collect needs tabId and selector (the rows to collect)');
      await requireWebPage('dom_collect', tabId);
      const result = await inPage(tabId, 'collect', { selector: cmd.selector, attr: cmd.attr || null,
        idAttr: cmd.idAttr === undefined ? 'data-id' : (cmd.idAttr || null), up: (cmd.direction || 'up') === 'up',
        stepPx: num(cmd.stepPx, 0, 0, 100000), waitMs: num(cmd.waitMs, 900, 100, 5000),
        settleMs: num(cmd.settleMs, 6000, 1000, 30000),
        maxSteps: num(cmd.maxSteps, 200, 1, 2000), maxItems: num(cmd.maxItems, 5000, 1, 20000),
        maxChars: num(cmd.maxChars, 4000, 50, 20000), budgetMs: collectBudgetMs(cmd) });
      return { tabId, ...(result || { complete: false, items: [] }) };
    }

    case 'wait_for': {
      if (!cmd.selector && !cmd.text) throw new Error('wait_for needs selector or text');
      const deadline = Date.now() + Math.max(200, (cmd.timeout || 15) * 1000);
      const interval = Math.max(50, cmd.interval || 150);
      const expr = cmd.selector
        ? `(function(){var e=document.querySelector(${JSON.stringify(cmd.selector)});return e?{found:true,text:(e.innerText||'').slice(0,400)}:{found:false};})()`
        : `(function(){var t=document.body?document.body.innerText:'';var i=t.indexOf(${JSON.stringify(cmd.text)});return i<0?{found:false}:{found:true,text:t.slice(Math.max(0,i-200),i+600)};})()`;
      const t0 = Date.now();
      for (;;) {
        let r = null;
        try { r = await evaluate(expr); } catch (e) { r = null; }
        if (r && r.found) return { found: true, waitedMs: Date.now() - t0, text: r.text };
        if (Date.now() >= deadline) return { found: false, waitedMs: Date.now() - t0 };
        await new Promise((res) => setTimeout(res, interval));
      }
    }

    // Instant text entry, or human-paced typing. `human: true` sends one real
    // keyDown+textInput per character with jitter, so keydown listeners and
    // keystroke cadence see typing; plain mode is a single Input.insertText.
    case 'type': {
      const text = cmd.text == null ? '' : String(cmd.text);
      if (cmd.selector) {
        await evaluate(`(function(){var e=document.querySelector(${JSON.stringify(cmd.selector)});if(!e)throw new Error('not found: '+${JSON.stringify(cmd.selector)});var f=(e.matches('input,textarea,[contenteditable]'))?e:e.querySelector('input,textarea,[contenteditable]');(f||e).focus();return true;})()`);
      }
      if (!cmd.human) {
        await send('Input.insertText', { text });
        return { typed: text.length, mode: 'insert' };
      }
      const base = Math.max(4, Number(cmd.charDelayMs || 60));
      const jitter = Math.max(0, Number(cmd.jitterMs || 35));
      const wordPause = Math.max(0, Number(cmd.wordPauseMs || 0));
      // A keyDown carrying text lands the character; a gap before keyUp stops the
      // last character being dropped when two events arrive too close together.
      const settle = Math.max(0, Number(cmd.settleMs == null ? 12 : cmd.settleMs));
      const keyUp = cmd.keyUp !== false;
      const t0 = Date.now();
      let chars = 0;
      for (const ch of text) {
        if (wordPause && ch === ' ') await new Promise((r) => setTimeout(r, wordPause));
        // A virtual key code is only right for letters, digits, space and Enter.
        // Sending the ASCII value for punctuation (46 for '.') reads as Delete and
        // silently eats the character, so only set it where it is really a VK code.
        const ev = { type: 'keyDown', text: ch, unmodifiedText: ch, key: ch };
        if (/^[A-Za-z0-9]$/.test(ch)) ev.windowsVirtualKeyCode = ch.toUpperCase().charCodeAt(0);
        else if (ch === ' ') ev.windowsVirtualKeyCode = 32;
        else if (ch === '\n') ev.windowsVirtualKeyCode = 13;
        await send('Input.dispatchKeyEvent', ev);
        if (settle) await new Promise((r) => setTimeout(r, settle));
        if (keyUp) await send('Input.dispatchKeyEvent', { type: 'keyUp', key: ch });
        chars += 1;
        if (chars < text.length) await new Promise((r) => setTimeout(r, base + Math.random() * jitter));
      }
      const ms = Date.now() - t0;
      // Prove what actually landed: a dropped character must never pass silently.
      let landed = null;
      try {
        landed = await evaluate('(function(){var a=document.activeElement;if(!a)return null;if("value" in a)return a.value.length;return (a.innerText||"").length;})()');
      } catch (e) {}
      return {
        typed: chars, mode: 'human', ms,
        charsPerSec: +(chars / (ms / 1000)).toFixed(1),
        wpm: +((chars / 5) / (ms / 60000)).toFixed(1),
        landed, dropped: typeof landed === 'number' && cmd.fieldWasEmpty !== false ? chars - landed : null,
      };
    }

    // Put code straight into the page's editor: Monaco (LeetCode, CodePen, VS
    // Code web), CodeMirror 5, or a plain textarea. No typing, no key events.
    case 'editor_set': {
      const code = cmd.code == null ? '' : String(cmd.code);
      const idx = Number(cmd.modelIndex || 0);
      const r = await evaluate(`(function(code,idx){
        try{ if(window.monaco&&monaco.editor){var ms=monaco.editor.getModels();var m=ms[idx]||ms[0];if(m){m.setValue(code);return{via:'monaco',chars:m.getValue().length};}} }catch(e){}
        try{ var cm=document.querySelector('.CodeMirror');if(cm&&cm.CodeMirror){cm.CodeMirror.setValue(code);return{via:'codemirror5',chars:code.length};} }catch(e){}
        try{ var ta=document.querySelector('textarea');if(ta){var set=Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype,'value').set;set.call(ta,code);ta.dispatchEvent(new Event('input',{bubbles:true}));return{via:'textarea',chars:code.length};} }catch(e){}
        return{via:null,chars:0};
      })(${JSON.stringify(code)}, ${idx})`);
      if (!r || !r.via) throw new Error('no editor found (monaco/codemirror/textarea)');
      return r;
    }

    // One keystroke or shortcut, no button hunting. modifiers: 1 Alt, 2 Ctrl, 4 Cmd, 8 Shift.
    case 'press': {
      const keys = {
        Enter: { code: 'Enter', key: 'Enter', vk: 13, text: '\r' },
        Tab: { code: 'Tab', key: 'Tab', vk: 9, text: '\t' },
        Escape: { code: 'Escape', key: 'Escape', vk: 27, text: null },
        Backspace: { code: 'Backspace', key: 'Backspace', vk: 8, text: null },
        Space: { code: 'Space', key: ' ', vk: 32, text: ' ' },
      };
      const k = keys[cmd.key || 'Enter'];
      if (!k) throw new Error('unsupported key: ' + cmd.key + ' (Enter, Tab, Escape, Backspace, Space)');
      const modifiers = Number(cmd.modifiers || 0);
      const base = { modifiers, key: k.key, code: k.code, windowsVirtualKeyCode: k.vk, nativeVirtualKeyCode: k.vk };
      const plain = k.text && !modifiers;
      await send('Input.dispatchKeyEvent', { type: plain ? 'keyDown' : 'rawKeyDown', ...base, ...(plain ? { text: k.text } : {}) });
      await send('Input.dispatchKeyEvent', { type: 'keyUp', ...base });
      return { pressed: cmd.key || 'Enter', modifiers };
    }

    // Reload this extension from disk so an edited background.js goes live
    // without a click in chrome://extensions. Answer is posted first, then reload.
    case 'reload_extension': {
      setTimeout(() => { try { chrome.runtime.reload(); } catch (e) {} }, 400);
      return { reloading: true };
    }

    default:
      throw new Error('unknown command: ' + cmd.type);
  }
}

// ---------- long-poll loop ----------
// Exactly one loop may run. The alarm and the wake events below can fire at any
// time, and two concurrent loops split commands between them: one holds a long
// poll the other never sees, so calls look random and time out.
let polling = false;

// What brought THIS worker back, and when it started. Measured 4 Dec 2026 (row 16): after
// `reload_extension` the worker answered twice and then went silent with the bridge showing
// `pollers: 0 … last_poll_seconds_ago: 209.0`, and `open -a Dia` was what recovered it. Which
// event does that - the keepalive alarm, a window focus, a tab event, or a fresh start - was
// never recorded, so the fix would have been a guess. These three fields are that record, read
// from `status`; they are diagnostics only and no guard may depend on them.
const WORKER_STARTED_AT = Date.now();
let wakeReason = 'start';
let wakingSince = Date.now();

async function pollLoop() {
  if (polling) return;
  polling = true;
  try {
    for (;;) {
      let cmd = null;
      try {
        // The bridge holds an empty poll open for up to 25s (QUEUE_WAIT_S), so 40s of
        // silence means it is not coming back. Without this the fetch can hang for ever
        // on a half-open socket: `polling` stays true, no command is ever taken, and only
        // a browser restart recovers it. That is the mirror of the bridge-side bug fixed
        // on 26 Nov — same disease, other end. Aborting is safe: this fetch is only ever
        // waiting for work, never carrying a command out.
        const ctrl = new AbortController();
        const giveUp = setTimeout(() => ctrl.abort(), 40000);
        let res;
        try {
          res = await fetch(BRIDGE + '/cmd?ack=1', {
            cache: 'no-store',
            headers: { 'x-bridge-token': await bridgeToken() },
            signal: ctrl.signal,
          });
        } finally {
          clearTimeout(giveUp);
        }
        if (res.status === 200) cmd = await res.json();
        else await new Promise((r) => setTimeout(r, 500));
      } catch (e) {
        await new Promise((r) => setTimeout(r, 1000));
        continue;
      }
      if (!cmd || !cmd.id) continue;
      // Confirm before running: the bridge re-queues a command nobody confirmed, which is
      // safe only because a command is confirmed before it starts.
      // Run only on an accepted ack (200), or a 404 from an older bridge with no /ack. A 409
      // means the bridge gave it to another poller or withdrew it; no answer means we cannot
      // know, so skip: a missed command is reported, a doubled click is not.
      const ack = await post('/ack', { id: cmd.id, lease: cmd.lease });
      if (!ack || (ack.status !== 200 && ack.status !== 404)) continue;
      await ownedReady;
      let out;
      try {
        if (cmd.tabId != null) {
          const tab = await chrome.tabs.get(cmd.tabId).catch(() => null);
          const why = frozenTabRefusal(tab, cmd.type);
          if (why) throw new Error(why);
        }
        out = { id: cmd.id, ok: true, result: await runWithLimit(run(cmd), commandLimitMs(cmd), cmd.type) };
      } catch (e) {
        out = { id: cmd.id, ok: false, error: String(e && e.message ? e.message : e) };
      }
      try {
        // post() never throws; null means the bridge did not take it. Try once more.
        if (!(await post('/result', out))) {
          await new Promise((r) => setTimeout(r, 1000));
          await post('/result', out);
        }
      } catch (e) {
        // The bridge restarted mid-flight. Do not let this rejection kill the loop.
        await new Promise((r) => setTimeout(r, 1000));
      }
    }
  } finally {
    polling = false;
  }
}

// Manifest V3 kills the worker after ~30s without a chrome.* call or event, and a
// pending fetch does not count. This heartbeat is the only thing keeping it alive
// while the bridge has nothing to send.
let heartbeat = null;
function startHeartbeat() {
  if (heartbeat) return;
  heartbeat = setInterval(() => {
    try {
      chrome.runtime.getPlatformInfo(() => void 0);
    } catch (e) {
      heartbeat = null;
    }
  }, 20000);
}

function wake(reason) {
  wakeReason = reason || wakeReason;
  wakingSince = Date.now();
  startHeartbeat();
  pollLoop();
}

// MV3 suspends the worker after a short idle period; these events bring it back.
// 0.5 minutes is below Chromium's floor, so create() throws and nothing ever wakes the
// worker once Dia suspends it. One minute is the minimum that actually fires.
chrome.alarms.create('keepalive', { periodInMinutes: 1 });
chrome.alarms.onAlarm.addListener((a) => { if (a.name === 'keepalive') wake('alarm'); });
if (chrome.action && chrome.action.onClicked) chrome.action.onClicked.addListener(() => wake('action'));
chrome.runtime.onMessage.addListener((m, s, reply) => { wake('message'); reply({ ok: true }); return true; });
chrome.tabs.onActivated.addListener(() => wake('tab-activated'));
chrome.tabs.onUpdated.addListener(() => wake('tab-updated'));
chrome.windows.onFocusChanged.addListener(() => wake('focus'));
chrome.runtime.onStartup.addListener(() => wake('startup'));
chrome.runtime.onInstalled.addListener(() => wake('installed'));

wake('load');
