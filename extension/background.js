// BUILD is stamped into every status reply so a test can tell a freshly
// reloaded worker from the old one still answering. Bump it on every change
// that a test depends on, and on every behaviour change, even one no test
// depends on: `2026-12-03-orphan-scope` sat unchanged across four commits
// (5d7ad42 → a33ef54) whose behaviour differed, so the string could not answer
// "which build is running" on 3 Dec 2026 and a live sweep contradicted the
// code on disk. The `status` reply's `browser` field is the second,
// shape-level way to tell them apart; this string is the first.
const BUILD = '2026-12-27-background-tabs';
const SCOPED_PROTOCOL = 'handcium.scoped.v1';
// Only locally validated envelopes receive this symbol; JSON cannot provide it.
const SCOPED_WORK = Symbol('scoped browser work');
const scopedSnapshots = new Map(); // tabId -> latest live, caller-visible node set

// The extension worker. It takes commands from the bridge on this computer (bridge-loop.js)
// and carries them out in the user's own browser, mostly through chrome.debugger.
//
// Reading:  status list_tabs snapshot eval network body console shot
// Tabs:     attach detach create_tab close_tab activate_tab navigate tab_go
// Acting:   click fill type press editor_set wait_for batch cdp reload_extension
//           act, find, scroll, drag, mouse  (real input; 2026-11-26)
//           claim, release  (work in our own tab, never the user's; 2026-11-26)
//           env, pdf, cookies, storage, throttle, mock, inject, record
//             (proof kit, session and network control; 2026-11-26)
//
// Speed notes (2026-11-26): one command per action costs one round trip, and a
// call costs an agent seconds of its own time, not milliseconds of ours. So the
// steps of a job are collapsed into single commands: `batch` (many steps, one
// call), `wait_for` (event-driven instead of a blind sleep), `editor_set` (code
// straight into Monaco/CodeMirror), `type` (one instant Input.insertText instead
// of per-key events) and `press` (a shortcut instead of hunting a button).

import { batchRefusal, isWhatsAppUrl, needsWhatsAppPage, whatsAppTabRefusal, whatsAppTypeRefusal } from './whatsapp-guard.js';
import { domActRefusal, domActBatchRefusal, isActablePage, SEND_LABEL, SEND_ICON } from './dom-act-guard.js';
import { collectBudgetMs, commandLimitMs, frozenTabRefusal, runWithLimit, scrollSteps, scrollWaitMs } from './run-limits.js';
import { isEmptyShell, isWebPage, pageKind, isClosableOrphan, sweepableEmpty, tidyDecision } from './page-kind.js';
import { loadClaimedWindows, planAgentWindow, planWindowReuse, releaseWindow } from './window-lease.js';
import { adoptUnattributed, forgetTab, ownsLiveTab, recordOwner, RECOVERED_OWNER, requireCleanupAgent, tabsForRelease, unattributedFor } from './owners.js';
import { abandonedTabs, hostWindow, originOf, provenRecords } from './helper-tabs.js';
import { resolveCommandTab } from './command-tab.js';
import { attachRefusal, domReadRefusal, SENSITIVE_AUTOCOMPLETE_TOKENS } from './tab-ownership-guard.js';
import { createDialogWatch } from './dialog-watch.js';
import { isAttachableTabUrl, isListableTabUrl, tabAddress, validateWebUrl } from './url-guard.js';
import {
  cdpMethodRefusal,
  cookieDomainRefusal,
  cookieTabRefusal,
  cookieValuesForExport,
} from './cdp-guard.js';
import {
  buildInterceptCommand,
  clearTabCapture,
  deleteTabState,
  getTabState,
  networkRows,
  recordDebuggerEvent,
} from './tab-state.js';
import { signedFetch } from './bridge-auth.js';
import { createBridgeLoop, createKeepAwake } from './bridge-loop.js';
import { loadIdentity, pollPath, sanitizeProfileLabel } from './worker-identity.js';

// Worker identity and bridge URL come from chrome.storage.local (options page),
// defaulting to http://127.0.0.1:9777. See extension/worker-identity.js.
let identity = { workerId: '', profileLabel: '', bridgeUrl: 'http://127.0.0.1:9777' };
let identityReady = null;
function refreshIdentity() {
  identityReady = Promise.resolve()
    .then(() => loadIdentity(chrome.storage.local))
    .then((v) => { identity = v; })
    .catch(() => {});
  return identityReady;
}
refreshIdentity();
// Our own pages, so a window holding one of them can be told from a person's window.
const OUR_ORIGIN = chrome.runtime.getURL('');
const SHELL_URL = chrome.runtime.getURL('shell.html');
// A helper's window goes straight to the Dock: an unfocused window still lands on the
// screen of whoever is working. Browsers refuse a size together with this state.
const QUIET_WINDOW = { state: 'minimized' };
// Some browsers ignore that state. Found out once, by the first window, and then remembered:
// true, false, or null while unknown. See helper-tabs.js.
let canMinimize = null;
// Local bridge secret: read from bridge-token.txt beside this file, which is gitignored
// and written by handcium rotate-token --apply. A missing or empty file leaves the token blank and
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
const DEBUGGER_VERSION = '1.3';
let lastTabId = null;        // the most recently attached, for a command that names no tab
// Which tab each agent last named on this worker (4 Dec 2026). `lastTabId` is the worker's, so a
// command with no tab resolved to whatever the *last* caller attached - agent A read the page agent
// B had just attached. An identified caller now resolves to its own tab, or to a refusal
// (extension/command-tab.js). Callers with no identity keep `lastTabId`, for the probes.
const lastTabFor = new Map();  // agent id -> tab id
// Tabs this extension opened. Driving a tab the user opened himself is a different
// act: it moves under him and keystrokes land where he is typing. So the rules
// are his: work in our own tab, refuse his unless it is named (force), and only
// ever close what we opened.
const ownedTabs = new Set();
// Who may release which tab (4 Dec 2026, pagehands P1). 14 live servers shared the set above, so
// `release` closed every agent's tabs and nobody could safely call it. The set stays the UNION and
// stays the refusal's witness (`:855`); this map is only who-may-release. It comes back after a
// restart only through `provenRecords`.
const owners = new Map();   // tabId -> agentId
// A worker restart wipes globals, so the list of tabs we opened lives in session
// storage too (1 Dec 2026: after a reload, close_tab refused our own tab).
// Windows this extension created (3 Dec 2026). A window whose last tab closes is supposed to
// go with it, and on this build it did not always: the user found a pile of Dia windows, each with
// nothing in it, because a probe opened one per chat and only closed the tab. Remembering the
// window ids is what lets a later pass find them again after a worker restart.
const ownedWindows = new Set();
// Which live agent leases which owned window (15 Dec 2026): windowId ->
// agent, beside ownedWindows. Ephemeral by design, exactly like `owners`:
// never persisted, so a worker restart starts with no leases and a scoped
// ensure allocates fresh under the cap instead of trusting a stored id.
const windowOwners = new Map();
// Helpers working in a tab of a window a person has open: agent -> window. Never a claim on it.
const guests = new Map();
// What proves after a restart that a tab is still ours: the site it was last on, and when its
// helper last spoke. Kept with the owner in storage, because a reload of the extension does not
// stop the helpers. Their names are random, so a later one can never carry an old name.
const tabSites = new Map();   // tabId -> origin
const ownerSeen = new Map();  // agent -> ms
const lastActive = new Map(); // windowId -> the tab in front, for putting it back
let savedAt = 0;
// Window allocation is serialized on this promise chain (15 Dec 2026):
// prune, decide and create run as one unit, so two helpers ensuring at the
// same instant cannot both pass the cap check, and a duplicate ensure from
// one helper reuses the lease the first call just recorded.
let windowAllocChain = Promise.resolve();
function withWindowAllocLock(fn) {
  const run = windowAllocChain.then(fn, fn);
  windowAllocChain = run.then(() => {}, () => {});
  return run;
}
// Storage that survives a reload. `session` does not: measured 3 Dec 2026, after a
// reload_extension the extension had forgotten the window it made a minute earlier, so
// `tidy_windows` could no longer recognise it and the shell stayed on the user's screen. Local
// storage persists; ids are verified before use, and a stale one is dropped.
const ownedReady = chrome.storage.local.get(['ownedTabs', 'ownedWindows', 'tabRecords', 'canMinimize'])
  .then(async (v) => {
    if (typeof v?.canMinimize === 'boolean') canMinimize = v.canMinimize;
    for (const id of (v && v.ownedTabs) || []) ownedTabs.add(id);
    // A stored window id is a claim only while one of its tabs is still ours (3 Dec 2026:
    // window 489959722 was listed as ours with four of the user's tabs in it, so `new_window`
    // refused him a window and `tidy_windows` called his window ours). Dropping the id never
    // touches the screen - it only stops us claiming a window we no longer hold. It is also
    // what lets the orphan sweep see a shell Dia parked a start page in, since that sweep skips
    // any window still in `ownedWindows`.
    for (const id of await loadClaimedWindows(chrome, (v && v.ownedWindows) || [],
                                              (t) => ownedTabs.has(t))) ownedWindows.add(id);
    // Tab ids are reused across a browser restart, so a stored id that no longer exists must
    // be dropped too, or one of the user's tabs can later wear it and count as ours.
    const tabs = await chrome.tabs.query({});
    const live = new Set(tabs.map((t) => t.id));
    for (const id of [...ownedTabs]) if (!live.has(id)) forgetTab(ownedTabs, owners, id);
    for (const t of tabs) if (t.active) lastActive.set(t.windowId, t.id);
    // A helper outlives a reload of the extension, so it gets its own tabs back.
    for (const r of provenRecords(v?.tabRecords, tabs, (id) => ownedTabs.has(id) && !owners.has(id))) {
      recordOwner(owners, r.id, r.agent);
      tabSites.set(r.id, r.origin);
      ownerSeen.set(r.agent, Math.max(ownerSeen.get(r.agent) || 0, Number(r.seen) || 0));
      const wid = tabs.find((t) => t.id === r.id).windowId;
      if (!ownedWindows.has(wid)) guests.set(r.agent, wid);
      else if (!windowOwners.has(wid)) windowOwners.set(wid, r.agent);
    }
    // Worker start adopts the tabs nobody can be named for (5 Dec 2026, the user's
    // pick "Adopt at startup"). Without a record that still fits,
    // a tab claimed before a restart is ours and owned by nobody: `release` by that
    // agent closes nothing and - before the report - said nothing, and the tabs piled up in the
    // shared window. Re-owning them under `recovered` is bookkeeping only: nothing is closed
    // here, the union is not touched, a tab with a live owner is attributed and left alone, and
    // only ids already in `ownedTabs` (tabs this extension opened) can be claimed. One pass per
    // worker start - this restore chain runs once at module load, never on a command.
    // A recovered tab is reported, not evidence of a current live owner.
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
  for (const id of plan.drop) { ownedWindows.delete(id); windowOwners.delete(id); }
  if (plan.drop.length) saveOwned();
  return plan;
}

function tabRecords() {
  return [...ownedTabs].filter((id) => owners.has(id) && owners.get(id) !== RECOVERED_OWNER).map((id) => {
    const agent = owners.get(id);
    return { id, agent, origin: tabSites.get(id) || '', seen: ownerSeen.get(agent) ?? Date.now() };
  });
}

function saveOwned() {
  savedAt = Date.now();
  for (const id of [...tabSites.keys()]) if (!ownedTabs.has(id)) tabSites.delete(id);
  chrome.storage.local
    .set({ ownedTabs: [...ownedTabs], ownedWindows: [...ownedWindows], tabRecords: tabRecords() })
    .catch(() => {});
}

function heardFrom(agent) {
  if (typeof agent !== 'string' || !agent) return;
  ownerSeen.set(agent, Date.now());
  if (Date.now() - savedAt > 60_000) saveOwned();
}

function adoptTab(tabId, agent, url) {
  ownedTabs.add(tabId);
  recordOwner(owners, tabId, agent);
  if (agent) ownerSeen.set(agent, Date.now());
  tabSites.set(tabId, originOf(url));
  saveOwned();
}

// ---------- where a helper works ----------
// A window in the Dock, or null when this browser puts it on the screen instead.
async function openDockWindow(url) {
  if (canMinimize === false) return null;
  const win = await chrome.windows.create({ url, focused: false, ...QUIET_WINDOW });
  let state = win.state;
  // The Dock animation can take a moment.
  for (const until = Date.now() + 1500; state !== 'minimized' && Date.now() < until;) {
    await new Promise((r) => setTimeout(r, 100));
    state = (await chrome.windows.get(win.id).catch(() => null))?.state;
  }
  if (canMinimize !== (state === 'minimized')) {
    canMinimize = state === 'minimized';
    chrome.storage.local.set({ canMinimize }).catch(() => {});
  }
  if (canMinimize) return win;
  const now = await chrome.windows.get(win.id, { populate: true }).catch(() => null);
  const first = win.tabs?.[0]?.id;
  // Some browsers replace the first tab while the window opens, so its page counts as well.
  if (now?.tabs?.length === 1 && (now.tabs[0].id === first || now.tabs[0].url === url)) await chrome.windows.remove(win.id).catch(() => {});
  else if (first != null) await chrome.tabs.remove(first).catch(() => {});
  return null;
}

// The window a person already has open. Never opens one.
async function borrowWindow(agent) {
  const id = hostWindow(await chrome.windows.getAll({}), (w) => ownedWindows.has(w),
    guests.get(agent) ?? guests.values().next().value);
  if (id == null) {
    return { refused: true, reason: 'this browser profile has no open window, and a new one would land on the screen',
             fix: 'open a window in this profile, then try again' };
  }
  if (agent) guests.set(agent, id);
  return { windowId: id, reused: true, background: true };
}

// Browsers freeze a tab nobody looks at, some from the first second. A held web lock prevents it.
const HOLD = "navigator.locks?.request('handcium-' + Math.random(), () => new Promise(() => {})).catch(() => {}); 0";
async function keepAwakeHidden(tabId) {
  const pause = (ms) => new Promise((done) => setTimeout(done, ms));
  const call = (method, params) => Promise.race([
    chrome.debugger.sendCommand({ tabId }, method, params), pause(2000)]).catch(() => {});
  await call('Page.addScriptToEvaluateOnNewDocument', { source: HOLD });
  if (!(await chrome.tabs.get(tabId)).frozen) return call('Runtime.evaluate', { expression: HOLD });
  await chrome.tabs.reload(tabId);
  for (const until = Date.now() + 8000; Date.now() < until && (await chrome.tabs.get(tabId)).frozen;) await pause(100);
}

// A tab of ours in somebody else's window is never brought to the front.
async function staysHidden(tabId) {
  if (!ownedTabs.has(tabId)) return false;
  const tab = await chrome.tabs.get(tabId);
  return !ownedWindows.has(tab.windowId);
}

// The bridge gives back the tabs of a silent helper after ten minutes. If the bridge itself was
// gone, nobody does, so the extension looks once a minute.
async function closeAbandoned(now = Date.now()) {
  await ownedReady;
  const found = abandonedTabs(tabRecords(), await chrome.tabs.query({}), (id) => ownedWindows.has(id), now);
  for (const { id, agent } of found) {
    try {
      await closeOwned(agent, id, { detached: [], failedToDetach: [] });
      clearAttachment(id);
      forgetTab(ownedTabs, owners, id);
      guests.delete(agent);
    } catch { /* asked again in a minute */ }
  }
  if (found.length) saveOwned();
  return found.map((r) => r.id);
}
// Per-tab CDP capture and interception state keyed by tabId so concurrent
// attached sessions cannot read or clear each other's network, console,
// dialog, drag, init-script, or mock-rule state.
const tabStates = new Map(); // tabId -> {net, consoleLog, mockRules, lastDialog, lastDrag, initScripts}
const dialogWatch = createDialogWatch((tabId) => tabStates.get(tabId)?.lastDialog);
let screencast = null;       // {frames: [{ts, data}], format, quality, maxWidth}
let videoActive = false;     // frames go to the offscreen muxer instead of the caller

// Sends one answer or report. Never throws: null means the bridge did not take it.
async function post(path, payload) {
  await (identityReady || refreshIdentity());
  const request = { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(payload) };
  try {
    return await signedFetch(fetch, identity.bridgeUrl, await bridgeToken(), path, request);
  } catch {
    return null;
  }
}

// ---------- debugger calls ----------
async function sendTo(tabId, method, params = {}) {
  if (tabId == null) throw new Error('not attached to a tab');
  return chrome.debugger.sendCommand({ tabId }, method, params);
}

// The same call for the tab the current command is about.
const send = (method, params) => sendTo(attachedTabId, method, params);

function currentTab() {
  if (attachedTabId == null) throw new Error('not attached to a tab');
  return attachedTabId;
}

const currentState = () => (attachedTabId == null ? null : tabStates.get(attachedTabId) || null);

async function existingTab(tabId) {
  const found = await chrome.tabs.get(tabId).catch(() => null);
  if (found) return found;
  throw new Error('no such tab: ' + tabId);
}

async function attach(tabId, requiredOwner = null, opts = {}) {
  const force = opts.force === true;
  // Ownership first (PR24, strengthened): a foreign tab attached once with
  // force:true must not be re-driven by later unforced calls via the
  // already-attached fast path below.
  const ours = ownedTabs.has(tabId);
  if (attachRefusal(tabId, { ours, force })) {
    const t = await chrome.tabs.get(tabId).catch(() => null);
    throw new Error(attachRefusal(tabId, { ours, force, label: t && (t.title || t.url) }));
  }
  // An explicitly scoped command must not redirect another command's legacy selection.
  if (attached.has(tabId)) {
    if (requiredOwner == null) lastTabId = attachedTabId = tabId;
    return { tabId, already: true };
  }
  // A tab created a moment ago has no URL yet: chrome.tabs.create resolves
  // before the navigation commits, so asking too early reads url '' and looks
  // like an unattachable page (proved 2026-11-26, claim failed on it).
  // A slow site or computer can take longer than this wait. The address it is
  // loading is known from the start, so use that instead of refusing the tab.
  let tab = await existingTab(tabId);
  const deadline = Date.now() + 10_000;
  while (!tab.url && Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 60));
    tab = await existingTab(tabId);
  }
  const url = tabAddress(tab);
  if (!isAttachableTabUrl(url, OUR_ORIGIN, opts)) throw new Error('cannot attach to ' + (url || 'unknown').slice(0, 40));
  // A navigation wait above may outlive the lease. Check again before the debugger call.
  if (requiredOwner != null && !owns(requiredOwner, tabId)) throw new Error('tab ownership changed before attach');
  try {
    await chrome.debugger.attach({ tabId }, DEBUGGER_VERSION);
  } catch (e) {
    const m = String((e && e.message) || e);
    // Dia runs more than one service worker for this extension, and `chrome.debugger`
    // attaches per tab for the whole extension, not per worker. So the second worker to
    // touch this tab is told "Another debugger is already attached", by US. That used to
    // be thrown as "another extension's frame is in this tab", and a live lane on another
    // site (2 Dec 2026 08:01) gave up on a tab it could have driven. Adopt it instead: this
    // worker's own `attached` map still has to learn the tab, because the map is per worker.
    if (/Another debugger is already attached/i.test(m)) {
      if (requiredOwner != null) throw new Error('cannot prove this debugger belongs to this session');
      attached.set(tabId, true);
      attachedTabId = tabId;
      lastTabId = tabId;
      return { tabId, url, title: tab.title, adopted: true };
    }
    if (/different extension|another extension|target_closed/i.test(m)) {
      throw new Error(`cannot attach the debugger to tab ${tabId} (${m}). Another extension's frame or debugger is in this tab. ` +
        'Use the debugger-free tools instead: dom_read (text, controls, links), tab_go (navigate, reload, back), ' +
        'and dom_click / dom_fill on allowed sites.');
    }
    throw e;
  }
  if (requiredOwner != null && !owns(requiredOwner, tabId)) throw new Error('tab ownership changed during attach');
  attached.set(tabId, true);
  if (requiredOwner == null) lastTabId = attachedTabId = tabId;
  // A timed-out setup may resume after a later command selected another tab.
  // Pin each enable to this tab; never consult the shared selection after an await.
  const enable = (method, params = {}) => {
    if (!attached.has(tabId) || (requiredOwner != null && !owns(requiredOwner, tabId))) {
      throw new Error('attachment changed during setup');
    }
    return chrome.debugger.sendCommand({ tabId }, method, params);
  };
  await enable('Runtime.enable');
  await enable('Network.enable', { maxTotalBufferSize: 100000000, maxResourceBufferSize: 20000000 });
  await enable('Page.enable');
  await enable('Log.enable');
  await enable('DOM.enable');
  return { tabId, url, title: tab.title };
}

function clearAttachment(tabId) {
  scopedSnapshots.delete(tabId);
  attached.delete(tabId);
  deleteTabState(tabStates, tabId);
  forgetLastTab(tabId);
  if (lastTabId === tabId) lastTabId = attached.keys().next().value ?? null;
  if (attachedTabId === tabId) attachedTabId = lastTabId;
}

// A tab that is gone is nobody's last tab. Called wherever a tab stops being attached, so a reused
// tab id cannot inherit an agent's memory of the tab that had it before.
function forgetLastTab(tabId) {
  for (const [agent, tab] of lastTabFor) if (tab === tabId) lastTabFor.delete(agent);
}

function owns(agent, tabId) {
  return ownsLiveTab(ownedTabs, owners, agent, tabId);
}

async function detachOwned(agent, tabId, receipt) {
  if (!owns(agent, tabId)) throw new Error('cannot detach a tab outside this session');
  if (!attached.has(tabId)) return;
  try {
    await chrome.debugger.detach({ tabId });
  } catch (e) {
    receipt.failedToDetach.push(tabId);
    return;
  }
  clearAttachment(tabId);
  receipt.detached.push(tabId);
}

// A caller-supplied window id is never evidence. Derive the window from the live tab,
// and distinguish an unreadable snapshot from a window containing only this tab.
async function closeOwned(agent, tabId, receipt) {
  if (!owns(agent, tabId)) throw new Error('cannot close a tab outside this session');
  const tab = await chrome.tabs.get(tabId);
  if (tab?.id !== tabId || !Number.isSafeInteger(tab.windowId) || tab.windowId < 0) {
    throw new Error('cannot verify the tab window');
  }
  const wid = tab.windowId;
  const readWindow = async () => {
    const win = await chrome.windows.get(wid, { populate: true });
    if (win?.id !== wid || !Array.isArray(win.tabs) || !win.tabs.some(t => t.id === tabId)
        || !owns(agent, tabId)) throw new Error('cannot verify the tab in its window');
    return win;
  };
  let win = await readWindow();
  if (attached.has(tabId)) {
    await detachOwned(agent, tabId, receipt);
    if (receipt.failedToDetach.includes(tabId)) throw new Error('could not detach this tab');
    // A sibling may have arrived, or the tab moved, during debugger teardown.
    win = await readWindow();
  }
  if (!owns(agent, tabId)) throw new Error('tab ownership changed during cleanup');
  if (ownedWindows.has(wid) && win.tabs.length === 1 && win.focused === false) {
    // Dia parks a start page if the last tab is closed separately. Never sweep a window
    // after releasing its last proven owner: a new occupant could be somebody else's tab.
    await chrome.windows.remove(wid);
    ownedWindows.delete(wid);
    windowOwners.delete(wid);
    return { windowClosed: wid };
  }
  await chrome.tabs.remove(tabId);
  const sharedWith = win.tabs.filter(t => t.id !== tabId && ownedTabs.has(t.id)
    && owners.has(t.id) && owners.get(t.id) !== RECOVERED_OWNER
    && owners.get(t.id) !== agent).map(t => t.id);
  return { windowKept: wid, sharedWith };
}

// ---------- what the browser tells us ----------
chrome.debugger.onEvent.addListener(({ tabId } = {}, method, params) => {
  if (!attached.has(tabId)) return;
  if (['Page.frameNavigated', 'Page.navigatedWithinDocument', 'DOM.documentUpdated',
    'Runtime.executionContextsCleared'].includes(method)) scopedSnapshots.delete(tabId);
  try {
    if (recordDebuggerEvent(tabStates, tabId, method, params)) {
      if (method === 'Page.javascriptDialogOpening') dialogWatch.opened(tabId);
      return;
    }
    if (method === 'Page.screencastFrame') {
      if (screencast) {
        screencast.frames.push({ ts: Date.now(), data: params.data, sessionId: params.sessionId });
        if (screencast.frames.length > (screencast.maxFrames || 600)) screencast.frames.shift();
      }
      // In video mode the frames are painted and recorded offscreen instead of
      // being handed back, so a long walk never piles up in the worker's memory.
      if (videoActive) {
        chrome.runtime.sendMessage({ target: 'offscreen', type: 'frame', data: params.data }).catch(() => {});
      }
      sendTo(tabId, 'Page.screencastFrameAck', { sessionId: params.sessionId }).catch(() => {});
    } else if (method === 'Fetch.requestPaused') {
      handleIntercept(tabId, params).catch(() => {});
    }
  } catch { /* one odd event must not stop the rest */ }
});

// Mocking a response means holding the browser's request open until we answer it.
// Nothing else can bend the network from inside an extension: the request has to
// be paused at the browser, then either fulfilled with our own body or let through.
async function handleIntercept(tabId, p) {
  const st = tabStates.get(tabId);
  const reply = buildInterceptCommand(st ? st.mockRules : [], p);
  return sendTo(tabId, reply.method, reply.params);
}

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

// The user closed the debugger bar, the tab went away, or another tool took over.
chrome.debugger.onDetach.addListener(({ tabId }, reason) => {
  scopedSnapshots.delete(tabId);
  if (!attached.has(tabId)) return;
  clearAttachment(tabId);
  post('/report', { stage: 'detached', reason });
});

chrome.tabs.onRemoved.addListener(async (tabId) => {
  scopedSnapshots.delete(tabId);
  deleteTabState(tabStates, tabId);
  await ownedReady; // a wake restore must not re-add a tab that just closed
  forgetTab(ownedTabs, owners, tabId);
  if (attached.has(tabId)) clearAttachment(tabId);
  else forgetLastTab(tabId);
  saveOwned();
});

chrome.tabs.onUpdated.addListener((tabId, change) => {
  if (!change.url || !ownedTabs.has(tabId) || tabSites.get(tabId) === originOf(change.url)) return;
  tabSites.set(tabId, originOf(change.url));
  saveOwned();
});

chrome.tabs.onActivated.addListener(({ tabId, windowId }) => { lastActive.set(windowId, tabId); });

// A page in our hidden tab can open a tab of its own, in front. It is ours too, and the tab the
// person was looking at comes back. When our own tab is in front, a person opened it.
chrome.tabs.onCreated.addListener((tab) => {
  const agent = owners.get(tab.openerTabId);
  const front = lastActive.get(tab.windowId);
  if (!ownedTabs.has(tab.openerTabId) || ownedTabs.has(tab.id) || !agent || agent === RECOVERED_OWNER
      || ownedWindows.has(tab.windowId) || front == null || front === tab.openerTabId) return;
  adoptTab(tab.id, agent, tab.pendingUrl || tab.url);
  if (tab.active && front !== tab.id) chrome.tabs.update(front, { active: true }).catch(() => {});
});

// ---------- reading the page ----------
async function evaluate(expression, awaitPromise = false, call = send) {
  const reply = await call('Runtime.evaluate', { expression, awaitPromise, returnByValue: true });
  const failure = reply.exceptionDetails;
  if (failure) throw new Error(failure.exception?.description || failure.text || 'evaluate failed');
  return reply.result?.value;
}

const SNAPSHOT_ROWS = 400;
const SNAPSHOT_NAME = 120;

// The page as a screen reader sees it: only things that have a name and can be pointed at.
async function summarizeA11y(call = send) {
  const tree = await call('Accessibility.getFullAXTree');
  const rows = [];
  for (const { ignored, role, name, backendDOMNodeId } of tree.nodes) {
    if (ignored || !role || !name?.value || !backendDOMNodeId) continue;
    rows.push({ role: role.value, name: String(name.value).slice(0, SNAPSHOT_NAME), backendNodeId: backendDOMNodeId });
    if (rows.length === SNAPSHOT_ROWS) break;
  }
  return rows;
}

// ---------- element targeting with real input ----------
// `el.click()` and `querySelector` only reach the light DOM of the top document:
// a closed shadow root or an iframe is invisible to both. The accessibility tree
// is not. It lists the button inside a closed shadow root with its own
// backendNodeId (proved 2026-11-26 on tests/fixtures/gap-probe.html). So every
// action resolves its element through the AX tree or a node id, then sends real
// mouse input at its box, which is what opens hover menus and fires the events a
// framework is actually listening for.
//
// A ref is "e<backendNodeId>": stable for the life of the document, so a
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

// Browsers answer mouse input in a hidden tab only after a five second timeout per event, and
// agents work in hidden tabs most of the time. This makes one tab act as if it were in front
// while the work runs. It changes nothing on screen and does not touch the user's focus.
async function whileAwake(tabId, work) {
  const wake = (enabled) => Promise.race([
    chrome.debugger.sendCommand({ tabId }, 'Emulation.setFocusEmulationEnabled', { enabled }),
    new Promise((done) => setTimeout(done, 1000)),
  ]).catch(() => {}); // an older browser without it still works, only slower
  await wake(true);
  try {
    return await work();
  } finally {
    if (attached.has(tabId)) await wake(false);
  }
}

// A hidden tab ignores the end of a size override until it is shown again, so keep it awake
// until the page has its own size back.
function restoreSize(tabId, sendTo) {
  const pause = (ms) => new Promise((done) => setTimeout(done, ms));
  const size = () => Promise.race([evaluate('innerWidth + "x" + innerHeight', false, sendTo), pause(500)]).catch(() => {});
  return whileAwake(tabId, async () => {
    const before = await size();
    const result = await sendTo('Emulation.clearDeviceMetricsOverride', {});
    for (const until = Date.now() + 2000; Date.now() < until && await size() === before;) await pause(50);
    return result;
  });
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

// ---------- commands ----------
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

// The ownership and page check every WhatsApp-only tool runs first: the send selector
// matches any page with a Send button, so an unowned or wrong tab must never be driven.
async function requireWhatsApp(type, tabId, agent) {
  if (tabId == null) throw new Error(`${type} needs tabId`);
  const ours = agent ? owners.get(tabId) === agent : ownedTabs.has(tabId);
  const tab = await chrome.tabs.get(tabId);
  const refusal = whatsAppTabRefusal(type, tab && tab.url, { ours });
  if (refusal) throw new Error(refusal);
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

async function removeEmptyShellSiblings(windowId, keepTabId, { requireOwner = false, agent = null } = {}) {
  const sibs = await chrome.tabs.query({ windowId }).catch(() => []);
  for (const s of sibs) {
    if (s.id !== keepTabId && ownedTabs.has(s.id) && isEmptyShell(s.url, OUR_ORIGIN)) {
      if (requireOwner && (!owns(agent, s.id) || s.url !== SHELL_URL)) continue;
      try { await chrome.tabs.remove(s.id); } catch (e) { continue; }
      if (!requireOwner || owns(agent, s.id)) forgetTab(ownedTabs, owners, s.id);
    }
  }
  saveOwned();
}

// Frameworks such as React replace `value` on the field itself, so the text goes through the
// browser's own setter, followed by the two events a person's typing would cause.
const TYPE_INTO_FIELD = `function (text) {
  const kind = this.tagName === 'TEXTAREA' ? HTMLTextAreaElement : HTMLInputElement;
  this.focus();
  Reflect.set(kind.prototype, 'value', text, this);
  for (const name of ['input', 'change']) this.dispatchEvent(new Event(name, { bubbles: true }));
  return this.value;
}`;

async function run(cmd) {
  if (cmd[SCOPED_WORK]?.done) throw new Error('scoped request expired');
  if (['screenshot', 'uid_click', 'uid_fill', 'uid_hover', 'uid_drag', 'uid_eval'].includes(cmd.type) && !cmd[SCOPED_WORK]) {
    throw new Error('operation requires the scoped protocol');
  }
  // A refused cleanup must not first replace the caller's last tab with the foreign id.
  const cleanup = ['release', 'detach', 'close_tab', 'close_window'].includes(cmd.type);
  // ACP names its exact tab. Verify even tab-agnostic operations such as activate_tab
  // and tab_go before they touch the browser. A claim has no existing target to prove.
  const verifyOwner = cmd.requireOwner === true
    && (cmd.tabId != null || cmd.type === 'attach' || !TAB_AGNOSTIC.has(cmd.type));
  if (cleanup || verifyOwner) {
    await ownedReady;
    requireCleanupAgent(cmd.agent);
    if (verifyOwner && !owns(cmd.agent, cmd.tabId)) throw new Error('command requires a tab owned by this session');
  }
  // Never reattach to chase a UID. It must still belong to this exact snapshot.
  if (cmd[SCOPED_WORK] && cmd.backendNodeId != null) requireSnapshotNode(cmd);
  if (cmd.type === 'uid_fill') {
    for (const field of cmd.fields) requireSnapshotNode(cmd, field.backendNodeId);
  }
  if (cmd.type === 'uid_drag') requireSnapshotNode(cmd, cmd.toNodeId);
  if (cmd.type === 'uid_eval') cmd.args.forEach((arg) => { if ('node' in arg) requireSnapshotNode(cmd, arg.node); });
  // One command, one tab. Dia can hold two service-worker instances at once, each
  // with its own `attachedTabId` (measured 2026-11-27: one held a closed tab, the
  // other the live one), so a bare command failed about half the time with
  // "No tab with given id 489952354". A caller that names a tabId is now attached
  // to that tab here, on whichever instance answered, and the command just works.
  if (cmd.tabId != null && !TAB_AGNOSTIC.has(cmd.type) && !attached.has(cmd.tabId)) {
    await attach(cmd.tabId, verifyOwner ? cmd.agent : null, { allowFile: cmd.allowFile === true });
    if (verifyOwner && (!owns(cmd.agent, cmd.tabId) || !attached.has(cmd.tabId))) {
      throw new Error('tab ownership changed during automatic attach');
    }
  }
  // A command that names a tab is that tab's command; one that does not is the caller's own last
  // tab, never another agent's - or a refusal when it has none (extension/command-tab.js).
  const pick = resolveCommandTab({
    tabId: cmd.tabId,
    agent: cmd.agent,
    tabAgnostic: TAB_AGNOSTIC.has(cmd.type),
    lastForAgent: lastTabFor,
    isAttached: (id) => attached.has(id),
  });
  if (!cleanup && !(verifyOwner && cmd.type === 'attach')) {
    if (pick.record) lastTabFor.set(pick.record, pick.tabId);
    if (!cmd.requireOwner) attachedTabId = pick.tabId;
  }
  if (pick.refusal) throw new Error(pick.refusal);
  // runWithLimit stops waiting, not the browser operation. Scoped CDP actions must never
  // follow a later command's selected tab, even if an earlier attach resumed after timeout.
  const sendTo = !verifyOwner ? send : (method, params = {}) => {
    if (cmd[SCOPED_WORK]?.done) throw new Error('scoped request expired');
    if (!owns(cmd.agent, cmd.tabId) || !attached.has(cmd.tabId)) throw new Error('lost scoped attachment');
    const run = () => chrome.debugger.sendCommand({ tabId: cmd.tabId }, method, params);
    return method === 'Page.handleJavaScriptDialog' ? run() : dialogWatch.run(cmd.tabId, run);
  };
  if (cmd.type === 'navigate' || cmd.type === 'tab_go' || (cmd.type === 'cdp' && cmd.method === 'Page.reload')) {
    scopedSnapshots.delete(cmd.tabId);
  }
  // An agent's history comes from the tab it named and proved it owns, never the last one used.
  const history = () => (verifyOwner ? getTabState(tabStates, cmd.tabId) : currentState());
  const proof = verifyOwner ? { tabId: cmd.tabId, ownerVerified: true } : {};
  switch (cmd.type) {
    case 'status': {
      await (identityReady || refreshIdentity());
      if (cmd.requireOwner) return { build: BUILD, scopedBrowserCommands: true, scopedProtocol: SCOPED_PROTOCOL,
        workerId: identity.workerId, profileLabel: identity.profileLabel };
      // `browser` is diagnostics only. It used to be described as how a Dia-only rule stays
      // Dia-only; measured 3 Dec 2026, Dia reports a stock Chrome UA (UA-CH brand `Chromium`),
      // so `browser` can never be 'dia' there and no guard may depend on it. The evidence for
      // a start-page shell is the URL (page-kind.js; measured 3 Dec 2026).
      const st = attachedTabId != null ? tabStates.get(attachedTabId) : null;
      return { build: BUILD, scopedBrowserCommands: true, scopedProtocol: SCOPED_PROTOCOL,
               workerId: identity.workerId, profileLabel: identity.profileLabel,
               attachedTabId, attached: [...attached.keys()],
               browser: /\bDia\//i.test(navigator.userAgent || '') ? 'dia' : 'chromium',
               network: st ? st.net.size : 0, console: st ? st.consoleLog.length : 0,
               // Lifecycle, so a reload that loses the poller can be read instead of guessed:
               // how long THIS worker has been alive, what last woke it, and which alarms the
               // browser still holds. Diagnostic only (row 16, 4 Dec 2026).
               workerStartedAt: WORKER_STARTED_AT,
               workerUptimeMs: Date.now() - WORKER_STARTED_AT,
               wakeReason, wakingSince, polling: bridgeLoop.active, heartbeat: keepAwake.running,
               alarms: await chrome.alarms.getAll().then(
                 (list) => (list || []).map((a) => ({
                   name: a.name, scheduledTime: a.scheduledTime, periodInMinutes: a.periodInMinutes ?? null,
                 }))).catch(() => null) };
    }

    case 'list_tabs': {
      const allowFile = cmd.allowFile === true;
      return (await chrome.tabs.query({}))
        .filter((t) => !cmd.requireOwner || owns(cmd.agent, t.id))
        // An agent's own tab stays listed while its page is still loading.
        .map((t) => (cmd.requireOwner ? { ...t, url: tabAddress(t) } : t))
        .filter((t) => isListableTabUrl(t.url, { allowFile }) || (cmd.requireOwner && t.url === 'about:blank'))
        .map((t) => ({ tabId: t.id, title: t.title, url: t.url, active: t.active, windowId: t.windowId,
          ours: ownedTabs.has(t.id), ...(cmd.requireOwner ? { ownerVerified: true } : {}) }));
    }

    // Open a tab of our own and attach to it in one step.
    case 'claim': {
      const targetUrl = (cmd.requireOwner && cmd.url === 'about:blank')
        ? 'about:blank'
        : (cmd.url ? validateWebUrl(cmd.url, 'claim') : SHELL_URL);
      const guest = !!cmd.requireOwner && !ownedWindows.has(cmd.windowId) && guests.get(cmd.agent) === cmd.windowId;
      if (cmd.requireOwner && !guest) {
        requireCleanupAgent(cmd.agent);
        if (!Number.isSafeInteger(cmd.windowId) || cmd.windowId <= 0) throw new Error('claim requires a managed window id');
        const win = await chrome.windows.get(cmd.windowId, { populate: true });
        // A recovered-owned tab (worker-restart adoption) does not poison the window:
        // refusing it would make every claim into a restarted worker's window fail
        // forever, with no in-band cleanup able to clear the leftover. Recovered tabs
        // stay recovered: they are never granted to this caller, the shell cleanup
        // below skips any shell this caller does not own, and release reports them
        // as unattributed instead of closing them.
        if (win?.id !== cmd.windowId || !ownedWindows.has(win.id) || !Array.isArray(win.tabs)
            || !win.tabs.length || !win.tabs.every(t => t.windowId === win.id && ownedTabs.has(t.id)
              && owners.has(t.id))) {
          throw new Error('claim requires a live managed window');
        }
        // A recorded lease is authoritative (15 Dec 2026): a window leased
        // to another session is refused even before its tabs are considered.
        // No entry means no live lease this worker knows of (legacy window),
        // and the checks above are the whole rule there.
        const leasedTo = windowOwners.get(win.id);
        if (leasedTo !== undefined && leasedTo !== cmd.agent) {
          throw new Error('claim requires a window leased to this session');
        }
      }
      // Background by default: an agent never takes the owner's screen, asked or not.
      const tab = await chrome.tabs.create({
        url: targetUrl,
        active: cmd.active === true && ownedWindows.has(cmd.windowId),
        ...(cmd.windowId != null ? { windowId: cmd.windowId } : {}),
      });
      if (cmd.requireOwner && (!Number.isSafeInteger(tab?.id) || tab.id <= 0 || tab.windowId !== cmd.windowId
          || (!guest && !ownedWindows.has(tab.windowId)) || ownedTabs.has(tab.id))) {
        throw new Error('claim did not create a new tab in the requested window');
      }
      adoptTab(tab.id, cmd.agent, tab.pendingUrl || tab.url || targetUrl);
      if (!ownedWindows.has(tab.windowId)) chrome.tabs.update(tab.id, { autoDiscardable: false }).catch(() => {});
      // A window has to be born with a tab, so `ensure_window` leaves an about:blank in it.
      // That placeholder would keep the window alive after the real chat's tab closes, which
      // is the same empty-window problem one layer down. Drop it now that a real tab is here.
      if (cmd.windowId != null && !guest) {
        await removeEmptyShellSiblings(cmd.windowId, tab.id, { requireOwner: !!cmd.requireOwner, agent: cmd.agent });
      }
      if (cmd.requireOwner && !owns(cmd.agent, tab.id)) throw new Error('claim ownership changed');
      const r = await attach(tab.id, cmd.requireOwner ? cmd.agent : null).catch(async (e) => {
        // Nobody else would ever close it: the caller never learns its number.
        if (guest && owns(cmd.agent, tab.id)) {
          await chrome.tabs.remove(tab.id).then(() => forgetTab(ownedTabs, owners, tab.id), () => {});
          saveOwned();
        }
        throw e;
      });
      if (guest) await keepAwakeHidden(tab.id);
      if (cmd.requireOwner) {
        const live = await chrome.tabs.get(tab.id);
        if (live?.id !== tab.id || live.windowId !== cmd.windowId || (!guest && !ownedWindows.has(cmd.windowId))
            || !owns(cmd.agent, tab.id) || !attached.has(tab.id)) {
          throw new Error('claim attachment not confirmed');
        }
      }
      // The tab this caller claimed is therefore its last named tab (4 Dec 2026): an unnamed
      // command from the same agent resolves to it, and never to another agent's tab.
      if (cmd.agent) lastTabFor.set(cmd.agent, tab.id);
      // The window is a lease, not a home (3 Dec 2026): Dia parks a start page in a
      // window whose last tab closes rather than closing it, so the caller is told which
      // window it borrowed and can give it back in `release`.
      return { ...r, tabId: tab.id, windowId: tab.windowId, ours: true,
        ...(cmd.requireOwner ? { ownerVerified: true } : {}) };
    }

    // The one window our chats live in: reuse the window we already made, or make it once.
    // A window per chat is what produced 32 empty Dia windows on the user's Mac (3 Dec 2026); the
    // measurement that made a window look necessary only needs the tab to be front *once*
    // (`probe_parallel_tabs.py`: a tab shown once keeps running in the background).
    case 'ensure_window': {
      const targetUrl = cmd.url ? validateWebUrl(cmd.url, 'ensure_window') : SHELL_URL;
      if (cmd.requireOwner) {
        // Scoped path (15 Dec 2026): one leased window per agent, cap 2,
        // allocated under the lock so prune, decide and create cannot
        // interleave. A duplicate ensure reuses the caller's own lease; a
        // caller at the cap is refused, never handed another agent's window.
        // The legacy path below is unchanged for unscoped callers.
        requireCleanupAgent(cmd.agent);
        return withWindowAllocLock(async () => {
          const plan = await pruneStaleWindows();
          const decision = planAgentWindow({ kept: plan.kept, windowOwners, agent: cmd.agent });
          if (canMinimize === false && decision.reuse == null) return borrowWindow(cmd.agent);
          if (decision.refused) {
            return { refused: true, reason: decision.reason, fix: decision.fix, windows: plan.kept };
          }
          if (decision.reuse != null) return { windowId: decision.reuse, reused: true };
          const win = await openDockWindow(targetUrl);
          if (!win) return borrowWindow(cmd.agent);
          ownedWindows.add(win.id);
          windowOwners.set(win.id, cmd.agent);
          const tab = (win.tabs && win.tabs[0]) || null;
          if (tab) adoptTab(tab.id, cmd.agent, targetUrl);
          saveOwned();
          return { windowId: win.id, reused: false, tabId: tab ? tab.id : null };
        });
      }
      const plan = await pruneStaleWindows();
      if (plan.reuse != null) return { windowId: plan.reuse, reused: true };
      const win = await openDockWindow(targetUrl);
      if (!win) return borrowWindow(cmd.agent);
      ownedWindows.add(win.id);
      const tab = (win.tabs && win.tabs[0]) || null;
      if (tab) adoptTab(tab.id, cmd.agent, targetUrl);
      saveOwned();
      return { windowId: win.id, reused: false, tabId: tab ? tab.id : null };
    }

    // A window of our own, for the parallel-tab measurement (2 Dec 2026). Dia freezes every tab
    // that is not in front of its own window, so the number of windows is the number of chats
    // that can really run at once. Created unfocused by default: the user's screen is his.
    //
    // REFUSED SINCE 3 DEC 2026 unless forced. `ensure_window` is the command agents call; this
    // one exists for the measurement and for a deliberate second window. On 3 Dec a probe called
    // it once per chat and left 32 empty windows on the user's Mac. A rule in a doc did not stop that;
    // the tool refusing does. force:true is for `probe_window_cap.py`'s control and for a
    // measurement the user has asked for, never for a normal session.
    case 'new_window': {
      const targetUrl = cmd.url ? validateWebUrl(cmd.url, 'new_window') : SHELL_URL;
      if (cmd.requireOwner) {
        // Scoped path (15 Dec 2026): the same cap-2 per-agent rule as
        // ensure_window, always unfocused. The >= 1 refusal below stays for
        // unscoped callers, who hold no lease to allocate against.
        requireCleanupAgent(cmd.agent);
        return withWindowAllocLock(async () => {
          const plan = await pruneStaleWindows();
          const decision = planAgentWindow({ kept: plan.kept, windowOwners, agent: cmd.agent });
          if (canMinimize === false && decision.reuse == null) return borrowWindow(cmd.agent);
          if (decision.refused) {
            return { refused: true, reason: decision.reason, fix: decision.fix, windows: plan.kept };
          }
          if (decision.reuse != null) return { windowId: decision.reuse, tabId: null, url: targetUrl };
          const win = await openDockWindow(targetUrl);
          if (!win) return borrowWindow(cmd.agent);
          const tab = (win.tabs && win.tabs[0]) || null;
          ownedWindows.add(win.id);
          windowOwners.set(win.id, cmd.agent);
          if (tab) adoptTab(tab.id, cmd.agent, targetUrl);
          saveOwned();
          return { windowId: win.id, tabId: tab ? tab.id : null, url: (tab && tab.url) || targetUrl };
        });
      }
      const plan = await pruneStaleWindows();
      if (canMinimize === false && cmd.force !== true) return borrowWindow(cmd.agent);
      if (plan.kept.length >= 1 && cmd.force !== true) {
        return {
          refused: true,
          reason: 'we already own a window (' + plan.kept.join(',') + ')',
          fix: 'call ensure_window and claim a tab into it; pass force:true only for a ' +
               'measurement the user asked for',
          windows: plan.kept,
        };
      }
      const win = await chrome.windows.create({
        url: targetUrl,
        focused: cmd.focus === true,
        width: cmd.width || 900,
        height: cmd.height || 600,
      });
      const tab = (win.tabs && win.tabs[0]) || null;
      ownedWindows.add(win.id);
      if (tab) adoptTab(tab.id, cmd.agent, targetUrl);
      saveOwned();
      return { windowId: win.id, tabId: tab ? tab.id : null, url: (tab && tab.url) || targetUrl };
    }

    // Close the windows we made that hold nothing but an empty page. Called when a session
    // closes its last chat, so a crashed or interrupted run cannot leave a shell behind.
    // Refuses to touch a window holding any tab of the user's by construction: it only looks at
    // windows in ownedWindows, and the decision (page-kind.js `sweepableEmpty`) keeps `his`
    // non-empty for any tab that is neither ours nor Dia's parked start page.
    //
    // The start page is the whole of 4 Dec 2026: Dia parks one - a tab id we never created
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
            windowOwners.delete(wid);
            saveOwned();
            await chrome.windows.remove(wid);
            closed.push(wid);
          }
        } catch (e) {
          ownedWindows.delete(wid);
          windowOwners.delete(wid);
          saveOwned();
        }
      }
      // Windows nobody remembers making, holding one tab that is not a real page: the shell a
      // crashed or pre-reload run leaves. Reported always; closed only on `orphans:true`, never
      // when it is the window in front, and only on positive evidence: a page THIS extension
      // serves (`shell.html`), or a `chrome://start-page/<guid>` shell, which is a Chromium
      // fork's own URL and one plain Chrome cannot display. about:blank and a New Tab are
      // reported and left alone: in any browser those can be a window a person just opened.
      // The URL is the evidence, because Dia reports a stock Chrome UA (page-kind.js;
      // measured 3 Dec 2026).
      const orphans = [];
      for (const w of await chrome.windows.getAll({ populate: true })) {
        if (ownedWindows.has(w.id)) continue;
        const tabs = w.tabs || [];
        if (tabs.length !== 1) continue;
        const u = tabs[0].url || '';
        if (isWebPage(u)) continue;
        orphans.push({ windowId: w.id, tabId: tabs[0].id, url: u, focused: !!w.focused,
                       kind: pageKind(u, OUR_ORIGIN), closable: isClosableOrphan(u, OUR_ORIGIN) });
      }
      if (cmd.orphans === true) {
        for (const o of orphans) {
          if (o.focused || !o.closable) continue;
          try {
            // Re-read immediately before removing: the sweep's list can be seconds old, and a
            // tab opened or a focus change in that gap must not cost the user a window.
            const again = await chrome.windows.get(o.windowId, { populate: true });
            const now = again.tabs || [];
            if ((now[0] && (now[0].url || '')) !== o.url) continue;
            if (!tidyDecision({ focused: !!again.focused, tabCount: now.length, url: o.url }, OUR_ORIGIN)) continue;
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
          state: w.state,
          focused: !!w.focused,
          tabCount: tabs.length,
          ours: ownedWindows.has(w.id),
          emptyOfHis: tabs.every((t) => t.ours),
          tabs: tabs,
        };
      });
    }

    // Only a positively identified private window containing this caller's tabs.
    case 'close_window': {
      const win = await chrome.windows.get(cmd.windowId, { populate: true });
      if (win?.id !== cmd.windowId || !ownedWindows.has(cmd.windowId) || win.focused !== false
          || !Array.isArray(win.tabs) || !win.tabs.length || !win.tabs.every(t => owns(cmd.agent, t.id))) {
        return { closed: false, why: 'not a verified private window of this session', windowId: cmd.windowId };
      }
      await chrome.windows.remove(cmd.windowId);
      for (const t of win.tabs) {
        if (!owns(cmd.agent, t.id)) continue;
        clearAttachment(t.id);
        forgetTab(ownedTabs, owners, t.id);
      }
      ownedWindows.delete(cmd.windowId);
      windowOwners.delete(cmd.windowId);
      saveOwned();
      return { closed: true, windowId: cmd.windowId };
    }

    // Exit and idle releases may omit windowId. Clean up only proven live owner tabs;
    // never turn a failed tab close into a wider window sweep.
    case 'release': {
      const receipt = { closed: [], detached: [], failedToClose: [], failedToDetach: [] };
      if (cmd.windowId != null) receipt.windowRemoved = false;
      for (const id of tabsForRelease(ownedTabs, owners, cmd.agent, cmd.includeRecovered === true)) {
        // includeRecovered is a legacy selector, never a grant over a recovered id.
        if (!owns(cmd.agent, id)) continue;
        try {
          const result = await closeOwned(cmd.agent, id, receipt);
          receipt.closed.push(id);
          if (owns(cmd.agent, id)) {
            clearAttachment(id);
            forgetTab(ownedTabs, owners, id);
          }
          if (cmd.windowId != null && result.windowClosed === cmd.windowId) receipt.windowRemoved = true;
          if (result.windowKept === cmd.windowId && result.sharedWith?.length) receipt.sharedWith = result.sharedWith;
        } catch (e) {
          receipt.failedToClose.push(id);
        }
      }
      // Give a leased window back through releaseWindow when this caller's
      // tabs are all closed (15 Dec 2026): closeOwned only removes a
      // window whose single tab it just closed, so a window left holding
      // only Dia's parked start page keeps its lease slot spent. Wired only
      // for the caller's own leased, unfocused window with zero failed
      // closes; releaseWindow re-reads the window and re-checks ownership
      // per remaining tab before removing anything.
      if (cmd.windowId != null && !receipt.failedToClose.length
          && windowOwners.get(cmd.windowId) === cmd.agent && ownedWindows.has(cmd.windowId)) {
        const liveWin = await chrome.windows.get(cmd.windowId, { populate: true }).catch(() => null);
        if (liveWin?.id === cmd.windowId && liveWin.focused === false) {
          const given = await releaseWindow(chrome, cmd.windowId,
            { ownedTabs, ownedWindows, windowOwners, owners, ourOrigin: OUR_ORIGIN, agent: cmd.agent });
          if (given.windowRemoved) receipt.windowRemoved = true;
          if (given.sharedWith?.length) receipt.sharedWith = given.sharedWith;
          if (!ownedWindows.has(cmd.windowId)) windowOwners.delete(cmd.windowId);
        }
      }
      if (receipt.windowRemoved === false) {
        receipt.why = receipt.failedToClose.length ? 'cleanup incomplete'
          : guests.has(cmd.agent) ? 'worked in a window that was already open' : 'no verified last private tab';
      }
      if (!receipt.failedToClose.length) guests.delete(cmd.agent);
      const unattributed = unattributedFor(ownedTabs, owners, cmd.agent);
      saveOwned();
      return { ...receipt, unattributed };
    }

    case 'attach': {
      const allowFile = cmd.allowFile === true;
      let tabId = cmd.tabId;
      if (!verifyOwner && !tabId) {
        const tabs = (await chrome.tabs.query({}))
          .filter((t) => isListableTabUrl(t.url, { allowFile }) && ownedTabs.has(t.id));
        if (!tabs.length) throw new Error('no tab of our own is open; use claim, or attach with a tabId and force:true');
        tabId = tabs[tabs.length - 1].id;
      }
      const attachedNow = await attach(tabId, verifyOwner ? cmd.agent : null, { force: !verifyOwner && cmd.force === true, allowFile });
      // These diagnostics are per-tab (tab-state.js). A scoped attach must not clear
      // this tab's capture on every re-attach; only a legacy attach starts it fresh.
      if (!verifyOwner) {
        clearTabCapture(tabStates, tabId);
      }
      if (verifyOwner && (!owns(cmd.agent, tabId) || !attached.has(tabId))) {
        throw new Error('tab ownership changed during attach');
      }
      if (cmd.agent) lastTabFor.set(cmd.agent, tabId);
      return verifyOwner ? { ...attachedNow, ownerVerified: true } : attachedNow;
    }

    case 'create_tab': {
      const targetUrl = validateWebUrl(cmd.url, 'create_tab');
      await ownedReady;
      // A private tab belongs in our window, not the user's: `chrome.tabs.create` with no windowId
      // lands in whatever window he is looking at, and `active:true` moves his selection even
      // when the window is not raised. Measured 3 Dec 2026 while checking parallel use: the
      // MCP server's `new_page` went through here with active:true.
      let windowId = cmd.windowId;
      if (cmd.requireOwner) {
        // Scoped path (15 Dec 2026): the tab must land in a window leased
        // to this caller. No first-owned-window fallback, no fresh shared
        // window: an unnamed or foreign windowId is refused before any tab
        // is made. The legacy fallback below is unchanged for unscoped calls.
        requireCleanupAgent(cmd.agent);
        const liveWin = (Number.isSafeInteger(windowId) && windowId > 0)
          ? await chrome.windows.get(windowId).catch(() => null) : null;
        if (!liveWin || liveWin.id !== windowId || (guests.get(cmd.agent) !== windowId
            && (!ownedWindows.has(windowId) || windowOwners.get(windowId) !== cmd.agent))) {
          throw new Error('create_tab requires a window leased to this session');
        }
      }
      if (windowId == null) {
        for (const id of [...ownedWindows]) {
          const w = await chrome.windows.get(id).catch(() => null);
          if (w) { windowId = id; break; }
          ownedWindows.delete(id);
          windowOwners.delete(id);
        }
        if (windowId == null) {
          const win = await openDockWindow(SHELL_URL);
          if (win) {
            ownedWindows.add(win.id);
            windowId = win.id;
            const placeholder = (win.tabs && win.tabs[0]) || null;
            if (placeholder) ownedTabs.add(placeholder.id);
          } else {
            const lent = await borrowWindow(cmd.agent);
            if (lent.refused) throw new Error(lent.reason + '; ' + lent.fix);
            windowId = lent.windowId;
          }
        }
        saveOwned();
      }
      const tab = await chrome.tabs.create({
        url: targetUrl, active: cmd.active === true && ownedWindows.has(windowId), windowId,
      });
      // The tab is the caller's own (6 Dec 2026): owned, so its release can close it, and its
      // last named tab, so its next unnamed command is this one - the same rule `claim` follows.
      // A created tab with no owner is unattributed and no identified release closes it. This is
      // bookkeeping only: `create_tab` never names or drives an existing tab.
      adoptTab(tab.id, cmd.agent, tab.pendingUrl || tab.url || targetUrl);
      if (cmd.agent) lastTabFor.set(cmd.agent, tab.id);
      // Drop the about:blank a fresh window is born with, so it cannot keep the window alive.
      if (ownedWindows.has(windowId)) await removeEmptyShellSiblings(windowId, tab.id);
      return { tabId: tab.id, url: tab.url || targetUrl, title: tab.title || '', ours: true,
               windowId };
    }

    case 'close_tab': {
      const result = await closeOwned(cmd.agent, cmd.tabId, { detached: [], failedToDetach: [] });
      if (owns(cmd.agent, cmd.tabId)) {
        clearAttachment(cmd.tabId);
        forgetTab(ownedTabs, owners, cmd.tabId);
      }
      // onRemoved may have forgotten the tab before windows.remove resolved.
      saveOwned();
      return { closed: cmd.tabId, ...result };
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
      if (verifyOwner && !owns(cmd.agent, tabId)) throw new Error('tab ownership changed before navigation');
      if (cmd.url) {
        const targetUrl = validateWebUrl(cmd.url, 'tab_go');
        await chrome.tabs.update(tabId, { url: targetUrl });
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
      const id = cmd.tabId;
      const { url, title, windowId } = await chrome.tabs.get(id);
      if (verifyOwner && !owns(cmd.agent, id)) throw new Error('tab ownership changed before activation');
      if (await staysHidden(id)) return { tabId: id, url, title, hidden: true };
      await chrome.tabs.update(id, { active: true });
      // Raising the window takes the owner's screen; only when the caller asks for it.
      if (cmd.focus === true && windowId != null) await chrome.windows.update(windowId, { focused: true });
      return { tabId: id, url, title };
    }

    // Answer an alert, confirm or prompt. OK unless the caller says otherwise.
    case 'dialog': {
      const answer = { accept: cmd.accept !== false };
      if (cmd.promptText != null) answer.promptText = cmd.promptText;
      await sendTo('Page.handleJavaScriptDialog', answer);
      const st = history();
      if (st) st.lastDialog = null;
      return { handled: true, ...proof };
    }

    case 'last_dialog': {
      const st = attachedTabId != null ? tabStates.get(attachedTabId) : null;
      return { dialog: st ? st.lastDialog : null };
    }

    case 'detach': {
      const receipt = { detached: [], failedToDetach: [] };
      const ids = cmd.tabId != null ? [cmd.tabId] : tabsForRelease(ownedTabs, owners, cmd.agent);
      for (const id of ids) await detachOwned(cmd.agent, id, receipt);
      return receipt;
    }

    case 'eval':
      // Await promises by default: `fetch(...).then(...)` otherwise serialises as
      // {} and looks like an empty result rather than a result not yet arrived.
      return { value: await evaluate(cmd.expression, cmd.awaitPromise !== false, sendTo) };

    case 'cdp': {
      const refusal = cdpMethodRefusal(cmd.method);
      if (refusal) throw new Error(refusal);
      if (['Page.bringToFront', 'Target.activateTarget'].includes(cmd.method)
          && await staysHidden(cmd.tabId ?? currentTab())) return { result: {}, hidden: true };
      if (cmd.method === 'Emulation.clearDeviceMetricsOverride') return { result: await restoreSize(cmd.tabId ?? currentTab(), sendTo) };
      return { result: await sendTo(cmd.method, cmd.params || {}) };
    }

    case 'upload_file': {
      if (!Array.isArray(cmd.files) || !cmd.files.length) throw new Error('upload_file needs files');
      if (cmd.backendNodeId == null || !Number.isFinite(Number(cmd.backendNodeId))) {
        throw new Error('upload_file needs backendNodeId');
      }
      const backendNodeId = Number(cmd.backendNodeId);
      const files = cmd.files.map((f) => String(f));
      await sendTo('DOM.setFileInputFiles', { files, backendNodeId });
      return { uploaded: true, files: files.length, backendNodeId, ...proof,
        ...(verifyOwner ? { snapshotId: cmd.snapshotId } : {}) };
    }

    case 'navigate': {
      const targetUrl = validateWebUrl(cmd.url, 'navigate');
      const { frameId, errorText = '' } = await sendTo('Page.navigate', { url: targetUrl });
      return { frameId, errorText: errorText || null };
    }

    case 'snapshot': {
      const scope = cmd[SCOPED_WORK];
      const current = scope && { id: scope.id, agent: cmd.agent, nodes: new Set() };
      if (current) scopedSnapshots.set(cmd.tabId, current);
      const els = await summarizeA11y(sendTo);
      const max = Math.max(1, Number(cmd.max || 400));
      const out = els.slice(0, max).map((e) => ({
        ref: 'e' + e.backendNodeId, role: e.role, name: e.name,
      }));
      const result = { count: els.length, shown: out.length, truncated: els.length > out.length, elements: out };
      if (!current) return result;
      if (scope.done || scopedSnapshots.get(cmd.tabId) !== current || !owns(cmd.agent, cmd.tabId)
          || !attached.has(cmd.tabId)) throw new Error('snapshot changed; request a new snapshot');
      for (const row of els.slice(0, out.length)) current.nodes.add(row.backendNodeId);
      return { ...result, tabId: cmd.tabId, ownerVerified: true, snapshotId: current.id };
    }

    case 'screenshot':
      return scopedScreenshot(cmd, sendTo);

    case 'uid_click':
      return scopedClick(cmd, sendTo);

    case 'uid_fill':
      return scopedFill(cmd, sendTo);

    case 'uid_hover':
      return whileAwake(cmd.tabId, () => scopedHover(cmd, sendTo));

    case 'uid_drag':
      return whileAwake(cmd.tabId, () => scopedDrag(cmd, sendTo));

    case 'uid_eval':
      return scopedEval(cmd, sendTo);

    // One command for every kind of interaction: click, dblclick, rightclick,
    // hover, focus, scroll-to, select, check, uncheck, by ref, selector, or the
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
      // again: scrolling to the destination after measuring the source is how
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
        const st = getTabState(tabStates, attachedTabId);
        st.lastDrag = null;
        await send('Input.setInterceptDrags', { enabled: true });
        try {
          await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: a.x, y: a.y, buttons: 0 });
          await send('Input.dispatchMouseEvent', { type: 'mousePressed', x: a.x, y: a.y, button: 'left', buttons: 1, clickCount: 1 });
          await send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: a.x + 8, y: a.y + 8, button: 'left', buttons: 1 });
          const deadline = Date.now() + 1500;
          while (!st.lastDrag && Date.now() < deadline) await new Promise((r) => setTimeout(r, 40));
          if (!st.lastDrag) throw new Error('the browser reported no drag: element may not be draggable');
          const data = st.lastDrag;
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
      const r = await whileAwake(currentTab(), () => perform(cmd.how || 'click', target, cmd));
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
      const text = cmd.value == null ? '' : String(cmd.value);
      return { value: await callOnNode(target.backendNodeId, TYPE_INTO_FIELD, [text]) };
    }

    case 'network': {
      const requests = networkRows(history(), cmd);
      return { count: requests.length, requests, ...proof };
    }

    case 'body': {
      if (verifyOwner && !history().net.has(cmd.requestId)) throw new Error('that request is not from this tab');
      const reply = await sendTo('Network.getResponseBody', { requestId: cmd.requestId });
      const base64Encoded = Boolean(reply.base64Encoded);
      const text = base64Encoded ? atob(reply.body) : reply.body;
      return { base64Encoded, length: text.length, body: text.slice(0, cmd.max || 4000), ...proof };
    }

    // Console with the things that make an error actionable: level filter, the
    // throwing frame, and an explicit clear instead of guessing at the buffer.
    case 'console': {
      const st = history();
      if (cmd.clear) {
        if (st) st.consoleLog.length = 0;
        return { cleared: true };
      }
      const log = st ? st.consoleLog : [];
      let rows = log.slice();
      if (cmd.level) {
        const want = Array.isArray(cmd.level) ? cmd.level : String(cmd.level).split(',');
        rows = rows.filter((e) => want.includes(e.level));
      }
      if (cmd.grep) rows = rows.filter((e) => (e.text || '').includes(cmd.grep));
      return { total: log.length, entries: rows.slice(-(cmd.limit || 100)), ...proof };
    }

    // ---------- proof kit ----------
    // A viewport and a colour scheme you can set are what turn "check it in dark
    // mode at 600px" from a manual routine into one call. Every one of these is
    // emulation: it changes what the page believes, never the user's real window.
    case 'env': {
      const out = {};
      if (cmd.reset) {
        await restoreSize(currentTab(), send);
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
      const tab = await chrome.tabs.get(currentTab());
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
      const st = getTabState(tabStates, currentTab());
      if (cmd.clear || (Array.isArray(cmd.rules) && !cmd.rules.length)) {
        st.mockRules = [];
        await send('Fetch.disable').catch(() => {});
        return { cleared: true, rules: 0 };
      }
      st.mockRules = (cmd.rules || []).map((r) => ({
        urlPattern: r.urlPattern || r.url || r.contains,
        status: r.status || 200,
        body: r.body,
        contentType: r.contentType || 'application/json',
        headers: r.headers,
      }));
      await send('Fetch.enable', { patterns: [{ urlPattern: '*' }] });
      return { rules: st.mockRules.length, patterns: st.mockRules.map((r) => r.urlPattern) };
    }

    // A script that runs before any page script on every load: the only way to
    // stub something the page reads at parse time.
    case 'inject': {
      const st = getTabState(tabStates, currentTab());
      if (cmd.clear) {
        for (const id of st.initScripts) await send('Page.removeScriptToEvaluateOnNewDocument', { identifier: id }).catch(() => {});
        st.initScripts = [];
        return { cleared: true };
      }
      if (!cmd.code) throw new Error('inject needs code');
      const r = await send('Page.addScriptToEvaluateOnNewDocument', { source: String(cmd.code) });
      st.initScripts.push(r.identifier);
      if (cmd.run) await evaluate(String(cmd.code));
      return { installed: st.initScripts.length, identifier: r.identifier, ranNow: !!cmd.run };
    }

    // Page recording, two ways. `mode:"frames"` (default) hands the caller the
    // raw frames with timestamps. `mode:"video"` paints them onto an offscreen
    // canvas and records that, so the caller gets a real .webm, the only route
    // on a machine with no ffmpeg.
    case 'record': {
      const action = cmd.action || 'start';
      const mode = cmd.mode === 'video' ? 'video' : 'frames';

      if (action === 'start') {
        // Emulation changes settle a frame later, so the viewport is read after a
        // short pause, otherwise a just-reset page still reports the old size and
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
          const offscreenUrl = chrome.runtime.getURL('offscreen.html');
          let hasOffscreen = false;
          if (typeof chrome.runtime.getContexts === 'function') {
            const contexts = await chrome.runtime.getContexts({
              contextTypes: ['OFFSCREEN_DOCUMENT'],
              documentUrls: [offscreenUrl],
            });
            hasOffscreen = contexts.length > 0;
          } else {
            const matchedClients = await clients.matchAll();
            hasOffscreen = matchedClients.some((c) => c.url === offscreenUrl);
          }
          if (!hasOffscreen) {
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
          if (!out || !out.base64) throw new Error('the recorder produced no video because the page never painted: ' + ((out && JSON.stringify(out)) || 'no answer'));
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
        // A child cannot change owners or drop an explicit owner check.
        try {
          const stepCmd = { ...c, agent: cmd.agent };
          if (cmd.requireOwner === true) {
            stepCmd.requireOwner = true;
            if (stepCmd.tabId == null && !TAB_AGNOSTIC.has(c.type)) stepCmd.tabId = cmd.tabId;
          }
          step.result = await run(stepCmd);
          step.ok = true;
        }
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
    // here types or sends (the user's approval, 28 Nov 2026).
    case 'dom_read': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error('dom_read needs tabId');
      const tab = await existingTab(tabId);
      const refusal = domReadRefusal(tab.url, { ours: ownedTabs.has(tabId), force: cmd.force === true, tabId });
      if (refusal) throw new Error(refusal);
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [cmd.mode || 'text', cmd.selector || null, Math.min(cmd.maxChars || 8000, 100000), !!cmd.scrollTopFirst, cmd.waitMs || 1500, SENSITIVE_AUTOCOMPLETE_TOKENS],
        func: async (mode, selector, maxChars, scrollTopFirst, waitMs, sensitiveAutocomplete) => {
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
            // Sensitive inputs (password or credential autocomplete) omit plaintext value,
            // returning value: null, redacted: true and valueLength (matching dom-page.js).
            const sensitiveSet = new Set(sensitiveAutocomplete || []);
            const isSensitive = (e) => {
              const type = (e.getAttribute('type') || e.type || '').trim().toLowerCase();
              if (type === 'password') return true;
              const ac = (e.getAttribute('autocomplete') || '').trim().toLowerCase();
              return ac ? ac.split(/\s+/).some((tok) => sensitiveSet.has(tok)) : false;
            };
            const sel = '[role=switch],[role=checkbox],input[type=checkbox],[role=combobox],select,[role=option],input:not([type=checkbox]):not([type=hidden]),textarea';
            return [...document.querySelectorAll(sel)].filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; })
              .map((e, i) => {
                let row = e.parentElement;
                for (let k = 0; k < 6 && row && (row.innerText || '').trim().length < 12; k++) row = row.parentElement;
                const raw = (e.value ?? e.innerText ?? '').toString();
                const sensitive = isSensitive(e);
                return { i, tag: e.tagName, role: e.getAttribute('role'), id: e.id || null, name: e.getAttribute('name'),
                  ariaLabel: e.getAttribute('aria-label'),
                  state: e.getAttribute('aria-checked') ?? e.getAttribute('data-state') ?? (e.checked === undefined ? null : e.checked),
                  ...(sensitive ? { value: null, redacted: true, valueLength: raw.length } : { value: raw.slice(0, 60) }),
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
      await requireWhatsApp('dom_search', tabId, cmd.agent);
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [String(cmd.text)],
        func: (text) => {
          if (location.origin !== 'https://web.whatsapp.com') return { searched: false, why: `page is now ${location.origin}; nothing was searched` };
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
      await requireWhatsApp('dom_type', tabId, cmd.agent);
      const text = cmd.text == null ? '' : String(cmd.text);
      const newlineRefusal = whatsAppTypeRefusal(text, { confirm: cmd.confirm === true });
      if (newlineRefusal) return { tabId, typed: false, sent: false, why: newlineRefusal };
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [text],
        func: (text) => {
          if (location.origin !== 'https://web.whatsapp.com') return { typed: false, why: `page is now ${location.origin}; nothing was typed` };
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
      await requireWhatsApp('dom_send', tabId, cmd.agent);
      if (cmd.confirm !== true) return { tabId, sent: false, why: 'needs confirm:true. Composing is not sending' };
      await chrome.scripting.executeScript({ target: { tabId }, files: ['dom-page.js'] });
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        func: () => {
          if (location.origin !== 'https://web.whatsapp.com') return { sent: false, why: `page is now ${location.origin}; nothing was sent` };
          const btn = document.querySelector('#main footer button[aria-label="Send"]')
            || document.querySelector('#main footer span[data-icon="send"]')?.closest('button')
            || document.querySelector('button[aria-label*="Send"]');
          if (!btn) return { sent: false, why: 'no send button on screen' };
          globalThis.__diaDom.clickElement(btn);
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
      await requireWhatsApp('dom_open_chat', tabId, cmd.agent);
      await chrome.scripting.executeScript({ target: { tabId }, files: ['dom-page.js'] });
      const [res] = await chrome.scripting.executeScript({
        target: { tabId },
        args: [cmd.title],
        func: (title) => {
          if (location.origin !== 'https://web.whatsapp.com') return { opened: false, why: `page is now ${location.origin}; nothing was opened` };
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
          const box = globalThis.__diaDom.clickElement(row);
          return { opened: true, tag: row.tagName, h: Math.round(box.height), w: Math.round(box.width) };
        },
      });
      return { tabId, ...(res ? res.result : { opened: false }) };
    }

    // Act without the debugger, on any web page (1 Dec 2026; every site since 4 Dec 2026).
    // A foreign extension frame vetoes chrome.debugger for a whole tab, but not
    // chrome.scripting, so dom-act-guard.js is what stands between these and a wrong tab
    // (a tab we did not open), and dom-page.js
    // refuses a send without confirm:true. Target: a CSS selector, or the visible text / aria-label of a control.
    case 'dom_click':
    case 'dom_fill':
    case 'dom_key': {
      const tabId = cmd.tabId != null ? cmd.tabId : attachedTabId;
      if (tabId == null) throw new Error(`${cmd.type} needs tabId`);
      const tab = await chrome.tabs.get(tabId);
      // Ours means this agent's own tab; fail closed without a matching agent.
      const ours = typeof cmd.agent === 'string' && cmd.agent !== '' && owners.get(tabId) === cmd.agent;
      const refusal = domActRefusal(cmd.type, tab && tab.url, {
        ours,
        force: cmd.force === true,
      });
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

function requireSnapshotNode(cmd, node = cmd.backendNodeId) {
  const entry = scopedSnapshots.get(cmd.tabId);
  if (!entry || cmd[SCOPED_WORK].done || !attached.has(cmd.tabId) || !owns(cmd.agent, cmd.tabId)
      || entry.agent !== cmd.agent || entry.id !== cmd.snapshotId || !entry.nodes.has(node)) {
    throw new Error('element not in the current snapshot of this tab; request a new snapshot');
  }
}

// No caller-supplied script, selector or screen coordinates. Match the MCP click
// semantics (DOM click, twice if requested), never fall back to another element.
async function scopedClick(cmd, sendTo) {
  const { tabId, backendNodeId, snapshotId } = cmd;
  const { object } = await sendTo('DOM.resolveNode', { backendNodeId });
  if (!object?.objectId) throw new Error('element no longer exists; request a new snapshot');
  try {
    requireSnapshotNode(cmd);
    // Consume before dispatch: a lost click reply must not make this UID replayable.
    scopedSnapshots.delete(tabId);
    const clicks = cmd.dblClick ? 2 : 1;
    const reply = await sendTo('Runtime.callFunctionOn', {
      objectId: object.objectId, returnByValue: true, arguments: [{ value: clicks }],
      functionDeclaration: `function(times) {
        if (!(this instanceof HTMLElement) || !this.isConnected) return 0;
        this.scrollIntoView({block: 'center', inline: 'nearest', behavior: 'instant'});
        for (let i = 0; i < times; i++) {
          if (!this.isConnected || this.matches(':disabled, [aria-disabled="true"]') || this.closest('[inert]')) return i;
          const r = this.getBoundingClientRect();
          const root = this.getRootNode();
          if (!(r.width > 0 && r.height > 0) || !root.elementFromPoint) return i;
          const hit = root.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
          if (!hit || !this.contains(hit)) return i;
          HTMLElement.prototype.click.call(this);
        }
        return times;
      }`,
    }).catch((e) => {
      if (e?.dialog) return e;
      throw e;
    });
    if (reply.dialog) {
      const { type, message } = reply.dialog;
      return { tabId, ownerVerified: true, backendNodeId, snapshotId, clicked: true, dialog: { type, message: message.slice(0, 200) } };
    }
    if (reply.exceptionDetails || reply.result?.value !== clicks || !owns(cmd.agent, tabId) || !attached.has(tabId)) {
      throw new Error('click not fully confirmed; inspect the page before any further action');
    }
    return { tabId, ownerVerified: true, backendNodeId, snapshotId, clicked: true, clicks };
  } finally {
    // Only this operation's remote object, never a shared object group.
    try { await sendTo('Runtime.releaseObject', { objectId: object.objectId }); } catch {}
  }
}

// This fixed, self-contained function runs in the elements' own JavaScript
// context. Resolve all objects and preflight the entire form before any setter.
// A page can react between fields, so re-check each one before mutating it.
function fillTextNodes(...other) {
  const values = other.pop(), nodes = [this, ...other];
  const sensitive = /pass(word|code|wd)?|pwd|otp|one.?time|pin\b|verif(y|ication)|auth|secret|token|card|cvv|cvc|credit|debit|billing|payment|account|iban|bank|routing|upi|wallet|ssn|aadhaar|security.?code|api.?key|private.?key|recovery|seed.?phrase/i;
  const accepts = (el, value) => {
    const plain = el instanceof HTMLInputElement && ['text', 'search'].includes(el.type);
    if (!plain && !(el instanceof HTMLTextAreaElement)) return false;
    if (!el.isConnected || el.readOnly || el.matches(':disabled, [aria-disabled="true"]')
        || el.closest('[inert], [hidden], [aria-hidden="true"]') || !el.getClientRects().length
        || (el.checkVisibility && !el.checkVisibility({ opacityProperty: true, visibilityProperty: true }))
        || (el.maxLength >= 0 && value.length > el.maxLength) || (plain && /[\r\n]/.test(value))) return false;
    const autocomplete = el.getAttribute('autocomplete')?.trim().toLowerCase();
    if (autocomplete && !['on', 'off'].includes(autocomplete)) return false;
    const idText = (el.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean)
      .map(id => el.ownerDocument.getElementById(id)?.textContent || '');
    const hints = [el.id, el.name, el.placeholder, el.title, el.getAttribute('aria-label'), ...idText,
      ...Array.from(el.labels || [], label => label.textContent)].join(' ');
    if (sensitive.test(hints) || el.form?.querySelector('input[type=password]')) return false;
    // A plain-looking field can still be an OTP/card control.
    if (/^\s*(?:\d[ -]?){4,19}\s*$/.test(value) || ['numeric', 'decimal'].includes(el.inputMode)) return false;
    return true;
  };
  if (nodes.length !== values.length || !nodes.every((el, i) => accepts(el, values[i]))) return 0;
  for (const [i, el] of nodes.entries()) {
    if (!accepts(el, values[i])) return i;
    const proto = el instanceof HTMLInputElement ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
    Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, values[i]);
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    if (!el.isConnected || el.value !== values[i]) return i;
  }
  return nodes.every((el, i) => el.isConnected && el.value === values[i]) ? nodes.length : 0;
}

async function scopedFill(cmd, sendTo) {
  const { tabId, fields, snapshotId } = cmd;
  const objects = [];
  try {
    for (const field of fields) {
      requireSnapshotNode(cmd, field.backendNodeId);
      const { object } = await sendTo('DOM.resolveNode', { backendNodeId: field.backendNodeId });
      if (!object?.objectId || objects.includes(object.objectId)) throw new Error('not a live distinct element');
      objects.push(object.objectId);
    }
    for (const field of fields) requireSnapshotNode(cmd, field.backendNodeId);
    scopedSnapshots.delete(tabId);
    // A single fixed function call also refuses objects from mixed frame contexts.
    // No caller-provided JS, no submit, no keyboard input and no field value in the reply.
    const reply = await sendTo('Runtime.callFunctionOn', {
      objectId: objects[0], functionDeclaration: fillTextNodes.toString(), returnByValue: true, silent: true,
      arguments: [...objects.slice(1).map(objectId => ({ objectId })), { value: fields.map(f => f.value) }],
    });
    if (reply.exceptionDetails || reply.result?.value !== fields.length || !owns(cmd.agent, tabId)
        || !attached.has(tabId)) throw new Error('unconfirmed');
    return { tabId, snapshotId, ownerVerified: true, filled: fields.map(f => f.backendNodeId) };
  } catch {
    // Chrome/page exceptions can include entered values. Do not forward them.
    throw new Error('fill refused or not fully confirmed; inspect the form before further action');
  } finally {
    for (const objectId of objects) {
      try { await sendTo('Runtime.releaseObject', { objectId }); } catch {}
    }
  }
}

async function snapshotCentre(backendNodeId, sendTo) {
  const { model } = await sendTo('DOM.getBoxModel', { backendNodeId });
  const q = model?.content ?? model?.border;
  if (!Array.isArray(q) || q.length !== 8 || !q.every(Number.isFinite)) throw new Error('cannot measure element');
  const x = Math.floor((q[0] + q[2] + q[4] + q[6]) / 4);
  const y = Math.floor((q[1] + q[3] + q[5] + q[7]) / 4);
  if (x < 0 || y < 0 || !Number.isSafeInteger(x) || !Number.isSafeInteger(y)) {
    throw new Error('element outside the viewport');
  }
  return { x, y };
}

// The caller's function, given real elements from its own snapshot next to plain values.
async function scopedEval(cmd, sendTo) {
  const { tabId, snapshotId, args } = cmd;
  const held = [];
  try {
    const values = [];
    for (const arg of args) {
      if (!('node' in arg)) { values.push({ value: arg.value }); continue; }
      const { object } = await sendTo('DOM.resolveNode', { backendNodeId: arg.node });
      if (!object?.objectId) throw new Error('element no longer exists; request a new snapshot');
      held.push(object.objectId);
      values.push({ objectId: object.objectId });
    }
    for (const arg of args) if ('node' in arg) requireSnapshotNode(cmd, arg.node);
    const reply = await sendTo('Runtime.callFunctionOn', {
      objectId: held[0], functionDeclaration: `function(...args) { return (${cmd.expression})(...args); }`,
      arguments: values, returnByValue: true, awaitPromise: true,
    });
    const failure = reply.exceptionDetails;
    if (failure) throw new Error(failure.exception?.description || failure.text || 'evaluate failed');
    return { tabId, snapshotId, ownerVerified: true, value: reply.result?.value };
  } finally {
    for (const objectId of held) {
      try { await sendTo('Runtime.releaseObject', { objectId }); } catch {}
    }
  }
}

// Works for pages that follow the mouse and for HTML drag and drop. The button is released even
// when the caller gives up half way, so a page is never left with something stuck to the pointer.
async function scopedDrag(cmd, sendTo) {
  const { tabId, backendNodeId, toNodeId, snapshotId } = cmd;
  await sendTo('DOM.scrollIntoViewIfNeeded', { backendNodeId });
  const from = await snapshotCentre(backendNodeId, sendTo);
  const to = await snapshotCentre(toNodeId, sendTo);
  const { cssLayoutViewport: view } = await sendTo('Page.getLayoutMetrics');
  if (!view || [from, to].some((p) => p.x >= view.clientWidth || p.y >= view.clientHeight)) {
    throw new Error('both elements must be visible at the same time');
  }
  requireSnapshotNode(cmd);
  requireSnapshotNode(cmd, toNodeId);
  scopedSnapshots.delete(tabId);

  const st = getTabState(tabStates, tabId);
  st.lastDrag = null;
  const mouse = (type, p, buttons) => ({ type, ...p, buttons,
    ...(type === 'mouseMoved' && !buttons ? {} : { button: 'left' }), ...(type === 'mouseMoved' ? {} : { clickCount: 1 }) });
  const cleanUp = (method, params) => (owns(cmd.agent, tabId) && attached.has(tabId)
    ? dialogWatch.run(tabId, () => chrome.debugger.sendCommand({ tabId }, method, params)) : Promise.reject(new Error('lost scoped attachment')));
  let released = false;
  await sendTo('Input.setInterceptDrags', { enabled: true });
  try {
    await sendTo('Input.dispatchMouseEvent', mouse('mouseMoved', from, 0));
    await sendTo('Input.dispatchMouseEvent', mouse('mousePressed', from, 1));
    const steps = 12;
    const started = Date.now();
    for (let i = 1; i <= steps && !st.lastDrag; i++) {
      // Some browsers answer a background tab about once a second. Go straight to the
      // last step there, so the drag ends well inside its time limit.
      if (i > 2 && Date.now() - started > 1500) i = steps;
      const at = { x: from.x + ((to.x - from.x) * i) / steps, y: from.y + ((to.y - from.y) * i) / steps };
      await sendTo('Input.dispatchMouseEvent', mouse('mouseMoved', at, 1));
      await new Promise((r) => setTimeout(r, 16));
    }
    if (st.lastDrag) {
      for (const type of ['dragEnter', 'dragOver', 'drop']) {
        await sendTo('Input.dispatchDragEvent', { type, ...to, data: st.lastDrag });
      }
    }
  } finally {
    st.lastDrag = null;
    released = await cleanUp('Input.dispatchMouseEvent', mouse('mouseReleased', to, 0)).then(() => true, () => false);
    await cleanUp('Input.setInterceptDrags', { enabled: false }).catch(() => {});
  }
  if (!released) throw new Error('drag not confirmed; inspect the page before any further action');
  return { tabId, snapshotId, ownerVerified: true, backendNodeId, toNodeId, dragged: true };
}

async function scopedHover(cmd, sendTo) {
  const { backendNodeId, tabId, snapshotId } = cmd;
  const { x, y } = await snapshotCentre(backendNodeId, sendTo);
  requireSnapshotNode(cmd);
  const hit = await sendTo('DOM.getNodeForLocation', { x, y });
  requireSnapshotNode(cmd);
  if (hit.backendNodeId !== backendNodeId) throw new Error('hit does not match the requested element');
  scopedSnapshots.delete(tabId);
  await sendTo('Input.dispatchMouseEvent', { type: 'mouseMoved', x, y, buttons: 0 });
  if (!owns(cmd.agent, tabId) || !attached.has(tabId)) throw new Error('hover not confirmed');
  return { tabId, snapshotId, ownerVerified: true, backendNodeId, hovered: true };
}

// CDP clip coordinates are the page-space TOP LEFT, not the element's centre.
// Do not silently capture a larger region when an element cannot be measured.
async function scopedScreenshot(cmd, sendTo) {
  const { tabId, format, backendNodeId, snapshotId } = cmd;
  const params = { format };
  if ('quality' in cmd) params.quality = cmd.quality;
  const metrics = await sendTo('Page.getLayoutMetrics');
  const viewport = metrics.cssLayoutViewport;
  let region = { x: 0, y: 0, width: viewport?.clientWidth, height: viewport?.clientHeight };
  if (backendNodeId != null) {
    requireSnapshotNode(cmd);
    const { model } = await sendTo('DOM.getBoxModel', { backendNodeId });
    const q = model?.border ?? model?.content;
    if (!Array.isArray(q) || q.length !== 8 || !q.every(Number.isFinite)
        || !Number.isFinite(viewport?.pageX) || !Number.isFinite(viewport?.pageY)) {
      throw new Error('cannot measure the selected element');
    }
    const x = Math.min(q[0], q[2], q[4], q[6]), y = Math.min(q[1], q[3], q[5], q[7]);
    region = { x: x + viewport.pageX, y: y + viewport.pageY,
      width: Math.max(q[0], q[2], q[4], q[6]) - x, height: Math.max(q[1], q[3], q[5], q[7]) - y };
  } else if (cmd.fullPage) {
    region = metrics.cssContentSize;
  }
  if (!region || ![region.x, region.y, region.width, region.height].every(Number.isFinite)
      || region.x < 0 || region.y < 0 || region.width <= 0 || region.height <= 0
      || region.width > 16384 || region.height > 16384 || region.width * region.height > 16777216) {
    throw new Error('invalid or oversized capture region');
  }
  if (cmd.fullPage || backendNodeId != null) {
    params.clip = { x: region.x, y: region.y, width: region.width, height: region.height, scale: 1 };
    params.captureBeyondViewport = true;
  }
  if (backendNodeId != null) requireSnapshotNode(cmd);
  const { data } = await sendTo('Page.captureScreenshot', params);
  if (!owns(cmd.agent, tabId) || !attached.has(tabId)) throw new Error('capture lost its attachment');
  if (backendNodeId != null) requireSnapshotNode(cmd);
  if (typeof data !== 'string' || !data || data.length % 4) throw new Error('image data unavailable');
  // Leave space for the bounded JSON receipt within the bridge's 4 MiB limit.
  if (data.length > 4 * 1024 * 1024 - 4096) throw new Error('image exceeds the bridge limit; use a smaller region or JPEG');
  if (/[^A-Za-z0-9+/=]/.test(data)) throw new Error('invalid image data');
  return { tabId, ownerVerified: true, format, base64: data,
    ...(backendNodeId != null ? { backendNodeId, snapshotId } : {}) };
}

// No targeting fields on the envelope: even an old worker that does not recognise
// this type cannot auto-attach a tab before rejecting it. This checks ownership
// labels within the authenticated local bridge, not per-agent authentication.
const SCOPED_FIELDS = new Map([
  ['status', []], ['list_tabs', []], ['ensure_window', []],
  ['claim', ['windowId', 'url', 'active']],
  ['release', ['windowId', 'why']],
  ['detach', ['tabId']], ['attach', ['tabId']], ['close_tab', ['tabId']],
  ['activate_tab', ['tabId', 'focus']], ['eval', ['tabId', 'expression', 'awaitPromise']],
  ['cdp', ['tabId', 'method', 'params']], ['snapshot', ['tabId', 'max']],
  ['screenshot', ['tabId', 'format', 'quality', 'fullPage', 'backendNodeId', 'snapshotId']],
  ['uid_click', ['tabId', 'backendNodeId', 'snapshotId', 'dblClick']],
  ['uid_hover', ['tabId', 'backendNodeId', 'snapshotId']],
  ['uid_drag', ['tabId', 'backendNodeId', 'toNodeId', 'snapshotId']],
  ['uid_fill', ['tabId', 'fields', 'snapshotId']],
  ['uid_eval', ['tabId', 'snapshotId', 'expression', 'args']],
  ['upload_file', ['tabId', 'backendNodeId', 'snapshotId', 'files']],
  ['network', ['tabId', 'limit']], ['body', ['tabId', 'requestId', 'max']],
  ['console', ['tabId', 'limit']], ['dialog', ['tabId', 'accept', 'promptText']],
  ['navigate', ['tabId', 'url']], ['tab_go', ['tabId', 'url', 'action', 'wait', 'hard']],
]);
const SCOPED_CDP = new Set(['Input.insertText', 'Input.dispatchKeyEvent', 'Input.dispatchMouseEvent', 'Page.reload',
  // Overrides belong to one tab and end when it is closed or detached.
  'Emulation.clearDeviceMetricsOverride', 'Emulation.setCPUThrottlingRate',
  'Emulation.setDeviceMetricsOverride', 'Emulation.setEmulatedMedia',
  'Emulation.setGeolocationOverride', 'Emulation.setUserAgentOverride',
  'Network.emulateNetworkConditions', 'Network.setExtraHTTPHeaders',
  'DOM.getDocument', 'DOM.pushNodesByBackendIdsToFrontend', 'CSS.enable', 'CSS.getMatchedStylesForNode']);
const positiveID = (n) => Number.isSafeInteger(n) && n > 0;
const isRecord = (o) => o !== null && typeof o === 'object' && !Array.isArray(o);
function scopedCommand(wire) {
  const cmd = wire.command;
  if (Object.keys(wire).some(k => !['id', 'lease', 'type', 'command'].includes(k)) || !isRecord(cmd)) {
    throw new Error('invalid scoped envelope');
  }
  const fields = SCOPED_FIELDS.get(cmd.type);
  // In particular: no request headers or cookies, raw CDP, global tidy, force, cross-tab batches, nested envelopes or caller-supplied IDs.
  // Optional targeting fields: lets the bridge/agent name the intended worker and
  // profile without changing the ownership rules; validated below when present.
  const TARGET_FIELDS = ['targetWorker', 'targetProfile'];
  if (!fields || Object.keys(cmd).some(k => !['agent', 'type', 'requireOwner', ...fields, ...TARGET_FIELDS].includes(k))) {
    throw new Error('unsupported scoped operation or fields');
  }
  if (('targetWorker' in cmd && (typeof cmd.targetWorker !== 'string' || !/^[0-9a-f]{16}$/.test(cmd.targetWorker)))
      || ('targetProfile' in cmd && (typeof cmd.targetProfile !== 'string'
        || cmd.targetProfile.length > 40 || sanitizeProfileLabel(cmd.targetProfile) !== cmd.targetProfile))) {
    throw new Error('invalid scoped target fields');
  }
  requireCleanupAgent(cmd.agent);
  if (cmd.agent.trim() !== cmd.agent || ('requireOwner' in cmd && cmd.requireOwner !== true)) {
    throw new Error('invalid scoped owner');
  }
  if (fields.includes('tabId') && (cmd.type !== 'detach' || 'tabId' in cmd)
      && (cmd.requireOwner !== true || !positiveID(cmd.tabId))) {
    throw new Error('scoped action requires an explicit owned tab');
  }
  if ((cmd.type === 'claim' || 'windowId' in cmd) && !positiveID(cmd.windowId)) {
    throw new Error('invalid managed window');
  }
  for (const k of ['active', 'hard', 'awaitPromise', 'accept']) {
    if (k in cmd && typeof cmd[k] !== 'boolean') throw new Error('invalid scoped flag');
  }
  if (('focus' in cmd && cmd.focus !== false) || ('why' in cmd && typeof cmd.why !== 'string')
      || ('max' in cmd && !positiveID(cmd.max)) || ('limit' in cmd && !positiveID(cmd.limit))
      || ('promptText' in cmd && typeof cmd.promptText !== 'string')
      || (cmd.type === 'body' && (typeof cmd.requestId !== 'string' || !cmd.requestId))
      || (cmd.type === 'upload_file' && (!Array.isArray(cmd.files) || cmd.files.length !== 1
        || typeof cmd.files[0] !== 'string' || !cmd.files[0]))
      || (cmd.type === 'uid_drag' && (!positiveID(cmd.toNodeId) || cmd.toNodeId === cmd.backendNodeId))
      || ('wait' in cmd && (!Number.isFinite(cmd.wait) || cmd.wait < 0))
      || (cmd.type === 'eval' && typeof cmd.expression !== 'string')) {
    throw new Error('invalid scoped arguments');
  }
  if (cmd.type === 'cdp' && (!SCOPED_CDP.has(cmd.method) || ('params' in cmd && !isRecord(cmd.params)))) {
    throw new Error('unsupported scoped debugger operation');
  }
  if (cmd.type === 'uid_eval') {
    if (typeof cmd.expression !== 'string' || typeof cmd.snapshotId !== 'string' || !/^[0-9a-f]{12}$/.test(cmd.snapshotId)
        || !Array.isArray(cmd.args) || !cmd.args.some((arg) => isRecord(arg) && 'node' in arg)
        || !cmd.args.every((arg) => isRecord(arg) && Object.keys(arg).length === 1
          && ('node' in arg ? positiveID(arg.node) : 'value' in arg))) {
      throw new Error('a function, a snapshot and at least one of its elements are required');
    }
  } else if (cmd.type === 'uid_fill') {
    if (!Array.isArray(cmd.fields) || !cmd.fields.length || cmd.fields.length > 32
        || typeof cmd.snapshotId !== 'string' || !/^[0-9a-f]{12}$/.test(cmd.snapshotId)) {
      throw new Error('fill requires a snapshot and 1 to 32 distinct text fields');
    }
    const unique = new Set(), encoder = new TextEncoder();
    let total = 0;
    for (const field of cmd.fields) {
      if (!isRecord(field) || Object.keys(field).length !== 2 || !positiveID(field.backendNodeId)
          || unique.has(field.backendNodeId) || typeof field.value !== 'string' || field.value.length > 4096) {
        throw new Error('invalid scoped text field');
      }
      unique.add(field.backendNodeId);
      const bytes = encoder.encode(field.value).length;
      total += bytes;
      if (bytes > 4096 || total > 32768) throw new Error('scoped text exceeds allowed size');
    }
  } else if (['uid_click', 'uid_hover', 'uid_drag', 'upload_file'].includes(cmd.type) || 'backendNodeId' in cmd || 'snapshotId' in cmd) {
    if (!positiveID(cmd.backendNodeId) || typeof cmd.snapshotId !== 'string'
        || !/^[0-9a-f]{12}$/.test(cmd.snapshotId) || ('dblClick' in cmd && typeof cmd.dblClick !== 'boolean')) {
      throw new Error('a specific element from a current scoped snapshot is required');
    }
  }
  if (cmd.type === 'screenshot' && (!['png', 'jpeg', 'webp'].includes(cmd.format)
      || ('quality' in cmd && (cmd.format === 'png' || !Number.isInteger(cmd.quality) || cmd.quality < 0 || cmd.quality > 100))
      || ('fullPage' in cmd && typeof cmd.fullPage !== 'boolean') || (cmd.fullPage && 'backendNodeId' in cmd))) {
    throw new Error('invalid scoped screenshot options');
  }
  if (cmd.type === 'tab_go' && ('url' in cmd ? 'action' in cmd : !['reload', 'back', 'forward'].includes(cmd.action))) {
    throw new Error('tab_go needs one URL or action');
  }
  if (cmd.type === 'claim' && !('url' in cmd)) return { ...cmd, url: 'about:blank', requireOwner: true };
  if (cmd.type === 'navigate' || 'url' in cmd) {
    if (!(cmd.type === 'claim' && cmd.url === 'about:blank')) {
      if (typeof cmd.url !== 'string' || !/^https?:\/\//i.test(cmd.url)
          || !['http:', 'https:'].includes(new URL(cmd.url).protocol)) {
        throw new Error('scoped navigation requires an HTTP(S) URL');
      }
    }
  }
  return { ...cmd, requireOwner: true };
}

function needsScopedWire(cmd) {
  if (!isRecord(cmd)) return true;
  if (cmd.requireOwner === true || 'command' in cmd || 'scopedProtocol' in cmd
      || String(cmd.type).startsWith('handcium.scoped.')
      || ['release', 'detach', 'close_tab', 'close_window', 'tidy_windows', 'uid_click',
        'uid_fill', 'uid_hover', 'uid_drag', 'uid_eval', 'screenshot'].includes(cmd.type)) return true;
  return cmd.type === 'batch' && Array.isArray(cmd.cmds) && cmd.cmds.some(needsScopedWire);
}

async function runPolled(cmd) {
  await ownedReady;
  heardFrom(cmd.agent);
  if (cmd.tabId != null) {
    // An ownership failure must not even query a foreign tab for its frozen state.
    if (cmd.requireOwner === true && !owns(cmd.agent, cmd.tabId)) throw new Error('tab not owned by this session');
    const tab = await chrome.tabs.get(cmd.tabId).catch(() => null);
    if (cmd.requireOwner === true && tab?.id !== cmd.tabId) throw new Error('cannot verify live tab');
    const why = frozenTabRefusal(tab, cmd.type);
    if (why) throw new Error(why);
  }
  return run(cmd);
}

// null = no accepted lease. Do not act, and never report a result for a lease
// that might now belong to another poller. Only an unscoped legacy call tolerates 404.
async function dispatchPolled(wire, acknowledge = post) {
  if (!isRecord(wire) || !wire.id) return null;
  const scoped = wire.type === SCOPED_PROTOCOL;
  if (scoped && (typeof wire.id !== 'string' || !/^[0-9a-f]{12}$/.test(wire.id) || !positiveID(wire.lease))) return null;
  const receipt = scoped ? { id: wire.id, lease: wire.lease, scopedProtocol: SCOPED_PROTOCOL } : { id: wire.id };
  try {
    const ack = await acknowledge('/ack', { ...receipt, lease: wire.lease });
    if (scoped) {
      if (ack?.status !== 200) return null;
      const echo = await ack.json();
      if (echo?.ok !== true || echo.scopedProtocol !== SCOPED_PROTOCOL
          || echo.id !== wire.id || echo.lease !== wire.lease) return null;
    } else if (!ack || (ack.status !== 200 && ack.status !== 404)) return null;
  } catch { return null; }
  try {
    if (!scoped && needsScopedWire(wire)) throw new Error('operation requires the scoped protocol');
    const cmd = scoped ? scopedCommand(wire) : wire;
    const scope = scoped && { id: wire.id, done: false };
    if (scope) cmd[SCOPED_WORK] = scope;
    try {
      const result = await runWithLimit(runPolled(cmd), commandLimitMs(cmd), cmd.type);
      return { ...receipt, ok: true, result };
    } finally {
      if (scope) scope.done = true; // timeout: stop subsequent scoped sendTo calls
    }
  } catch (e) {
    return { ...receipt, ok: false, error: String(e?.message || e) };
  }
}

// ---------- staying connected ----------
// What brought THIS worker back, and when it started. Measured 4 Dec 2026 (row 16): after
// `reload_extension` the worker answered twice and then went silent with the bridge showing
// `pollers: 0 … last_poll_seconds_ago: 209.0`, and `open -a Dia` was what recovered it. Which
// event does that - the keepalive alarm, a window focus, a tab event, or a fresh start - was
// never recorded, so the fix would have been a guess. These three fields are that record, read
// from `status`; they are diagnostics only and no guard may depend on them.
const WORKER_STARTED_AT = Date.now();
let wakeReason = 'start';
let wakingSince = Date.now();

// The bridge answers an empty poll within 25 seconds, so 40 seconds of silence means the
// connection is dead. Giving up is safe: this call only waits for work, it never carries any.
const POLL_LIMIT_MS = 40000;

async function takeCommand() {
  const limit = new AbortController();
  const timer = setTimeout(() => limit.abort(), POLL_LIMIT_MS);
  try {
    await (identityReady || refreshIdentity());
    const res = await signedFetch(fetch, identity.bridgeUrl, await bridgeToken(), pollPath(identity.workerId, identity.profileLabel),
      { method: 'GET', cache: 'no-store', signal: limit.signal });
    // Not awaited: a command that does not parse is dispatchPolled's to report.
    return res && res.status === 200 ? { command: res.json() } : null;
  } finally {
    clearTimeout(timer);
  }
}

const bridgeLoop = createBridgeLoop({
  take: takeCommand,
  handle: dispatchPolled,
  deliver: (answer) => post('/result', answer),
  sleep: (ms) => new Promise((done) => setTimeout(done, ms)),
});
const keepAwake = createKeepAwake(() => { chrome.runtime.getPlatformInfo(() => {}); });

function wake(reason) {
  wakeReason = reason || wakeReason;
  wakingSince = Date.now();
  keepAwake.start();
  bridgeLoop.start();
}

// If the browser stops this worker anyway, any of these events starts it again. An alarm
// cannot repeat faster than once a minute.
const WAKE_ALARM = { periodInMinutes: 1 };
chrome.alarms.create('keepalive', WAKE_ALARM);
chrome.alarms.onAlarm.addListener((a) => { if (a.name === 'keepalive') { wake('alarm'); closeAbandoned().catch(() => {}); } });
if (chrome.action && chrome.action.onClicked) chrome.action.onClicked.addListener(() => wake('action'));
chrome.runtime.onMessage.addListener((m, s, reply) => { wake('message'); reply({ ok: true }); return true; });
chrome.tabs.onActivated.addListener(() => wake('tab-activated'));
chrome.tabs.onUpdated.addListener((tabId, change) => {
  if (change.status === 'loading' || change.url != null) scopedSnapshots.delete(tabId);
  wake('tab-updated');
});
chrome.windows.onFocusChanged.addListener(() => wake('focus'));
chrome.storage.onChanged.addListener((changes, area) => {
  if (area !== 'local' || !changes) return;
  if (!['workerId', 'profileLabel', 'bridgeUrl'].some((k) => k in changes)) return;
  refreshIdentity();
  wake('settings');
});
chrome.runtime.onStartup.addListener(() => wake('startup'));
chrome.runtime.onInstalled.addListener(() => wake('installed'));

wake('load');
