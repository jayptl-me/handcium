# B5 — Audit of the extension we actually ship today

Read-only audit. Every file in `extension/` read end to end, plus the bridge side and the ops doc. No build, no browser, no edits.

## Files read

| File | Lines | Read |
|---|---|---|
| `extension/background.js` | 2,679 | Yes, in 6 slices (0–500, 500–1000, 1000–1500, 1500–2000, 2000–2679) |
| `extension/bridge-auth.js` | 135 | Yes, whole |
| `extension/bridge-token.txt` | 1 | Yes, whole (contains a hex token — not reproduced here) |
| `extension/cdp-guard.js` | 107 | Yes, whole |
| `extension/command-tab.js` | 64 | Yes, whole |
| `extension/dom-act-guard.js` | 88 | Yes, whole |
| `extension/dom-page.js` | 360 | Yes, whole |
| `extension/manifest.json` | 26 | Yes, whole |
| `extension/offscreen.html` | 10 | Yes, whole |
| `extension/offscreen.js` | 108 | Yes, whole |
| `extension/owners.js` | 153 | Yes, whole |
| `extension/page-kind.js` | 119 | Yes, whole |
| `extension/run-limits.js` | 81 | Yes, whole |
| `extension/shell.html` | 12 | Yes, whole |
| `extension/tab-ownership-guard.js` | 69 | Yes, whole |
| `extension/tab-state.js` | 176 | Yes, whole |
| `extension/url-guard.js` | 84 | Yes, whole |
| `extension/whatsapp-guard.js` | 103 | Yes, whole |
| `extension/window-lease.js` | 277 | Yes, whole |
| `internal/bridge/auth.go` | 105 | Yes, whole |
| `internal/bridge/bridge.go` | 1,422 | Yes, in 4 slices (0–200, 200–600, 600–1022, 1022–1422) |
| `internal/bridge/bridge_test.go` | 1,399 | Header only (first 30 lines) — test file, not needed for API inventory |
| `internal/bridge/client.go` | 304 | Yes, whole |
| `internal/bridge/client_test.go` | 478 | Header only (first 30 lines) — test file |
| `internal/bridge/owner_cleanup_test.go` | 343 | Header only (first 30 lines) — test file |
| `HANDCIUM-BRIDGE-OPERATIONS.md` | 28 | Yes, whole |

**Extension total: 4,729 lines across 19 files.**

---

## 1. Manifest

`extension/manifest.json` (26 lines), quoted in full:

```json
{
  "manifest_version": 3,
  "name": "Handcium",
  "version": "0.2.0",
  "description": "Drive the Dia browser you already have open: read pages, click, type, and talk to web AI chats through it.",
  "permissions": [
    "debugger",
    "tabs",
    "alarms",
    "storage",
    "offscreen",
    "scripting"
  ],
  "host_permissions": [
    "http://127.0.0.1:9777/*",
    "https://*/*",
    "http://*/*"
  ],
  "action": {
    "default_title": "Handcium"
  },
  "background": {
    "service_worker": "background.js",
    "type": "module"
  }
}
```

| Key | Value | `file:line` |
|---|---|---|
| `manifest_version` | `3` | `manifest.json:2` |
| `name` | `"Handcium"` | `manifest.json:3` |
| `version` | `"0.2.0"` | `manifest.json:4` |
| `permissions` | `debugger`, `tabs`, `alarms`, `storage`, `offscreen`, `scripting` | `manifest.json:6-13` |
| `host_permissions` | `http://127.0.0.1:9777/*`, `https://*/*`, `http://*/*` | `manifest.json:14-18` |
| `background.service_worker` | `"background.js"` | `manifest.json:23` |
| `background.type` | `"module"` | `manifest.json:24` |
| `action.default_title` | `"Handcium"` | `manifest.json:20` |

No `content_scripts`, no `web_accessible_resources`, no `options_page`, no `icons`.

---

## 2. Size

### Line count per file (extension/)

| File | Lines |
|---|---|
| `background.js` | 2,679 |
| `dom-page.js` | 360 |
| `window-lease.js` | 277 |
| `tab-state.js` | 176 |
| `owners.js` | 153 |
| `bridge-auth.js` | 135 |
| `page-kind.js` | 119 |
| `offscreen.js` | 108 |
| `cdp-guard.js` | 107 |
| `whatsapp-guard.js` | 103 |
| `dom-act-guard.js` | 88 |
| `url-guard.js` | 84 |
| `run-limits.js` | 81 |
| `tab-ownership-guard.js` | 69 |
| `command-tab.js` | 64 |
| `manifest.json` | 26 |
| `shell.html` | 12 |
| `offscreen.html` | 10 |
| `bridge-token.txt` | 1 |
| **Total** | **4,729** |

### Biggest functions in `background.js` by length

| Function | Lines | Starts at |
|---|---|---|
| `run(cmd)` — the entire command dispatch switch | 1,528 | `background.js:716` |
| `scopedCommand(wire)` — scoped envelope validator | 76 | `background.js:2380` |
| `attach(tabId, requiredOwner, opts)` | 71 | `background.js:196` |
| `perform(how, target, cmd)` — click/fill/select/etc via CDP | 55 | `background.js:580` |
| `pollLoop()` — long-poll loop | 48 | `background.js:2560` |
| `scopedScreenshot(cmd, sendTo)` | 41 | `background.js:2290` |
| `humanMove(x, y, opts)` — curved pointer motion | 37 | `background.js:508` |
| `scopedClick(cmd, sendTo)` | 35 | `background.js:2250` |
| `closeOwned(agent, tabId, receipt)` | 35 | `background.js:298` |
| `fillTextNodes(...)` — in-page form filler | 32 | `background.js:2255` |
| `scopedFill(cmd, sendTo)` | 30 | `background.js:2288` |
| `dispatchPolled(wire, acknowledge)` | 29 | `background.js:2510` |
| `humanWheel(px, opts)` | 24 | `background.js:548` |
| `axSearch(spec)` — accessibility tree search | 21 | `background.js:440` |
| `resolveTarget(spec)` | 20 | `background.js:462` |

`run()` at 1,528 lines is 57% of the entire file. It is one giant `switch(cmd.type)` with ~50 cases.

---

## 3. Every extension API used

All calls are `chrome.*` — zero `browser.*` calls anywhere. Counts are non-comment call sites.

| API namespace | Count | Example call sites (`file:line`) |
|---|---|---|
| `chrome.tabs` | 34 | `query` `:137`,`:801`,`:1153`; `get` `:201`,`:212`,`:302`,`:678`,`:702`,`:860`,`:1245`,`:1261`,`:1278`,`:1627`,`:1894`,`:2083`,`:2536`; `create` `:840`,`:1209`; `remove` `:329`,`:713`; `update` `:1249`,`:1280`; `reload` `:1251`; `goBack` `:1252`; `goForward` `:1253`; `onRemoved` `:390`; `onActivated` `:2670`; `onUpdated` `:2671` |
| `chrome.windows` | 22 | `get` `:308`,`:818`,`:1007`,`:1048`,`:1085`,`:1132`,`:1186`,`:1194`; `create` `:896`,`:913`,`:950`,`:977`,`:1200`; `remove` `:324`,`:1015`,`:1054`,`:1090`; `getAll` `:1033`,`:1059`,`:1067`; `update` `:1282`; `onFocusChanged` `:2675` |
| `chrome.runtime` | 15 | `getURL` `:60`,`:61`,`:68`,`:1778`; `sendMessage` `:354`,`:378`; `getContexts` `:1780`,`:1781`; `reload` `:2240`; `getPlatformInfo` `:2649`; `onMessage` `:2669`; `onStartup` `:2676`; `onInstalled` `:2677` |
| `chrome.scripting` | 10 | `executeScript` `:692`,`:693`,`:1898`,`:1973`,`:1998`,`:2025`,`:2026`,`:2047`,`:2048` (all in `background.js`) |
| `chrome.debugger` | 7 | See section 4 below |
| `chrome.alarms` | 3 | `create` `:2666`; `onAlarm` `:2667`; `getAll` `:794` |
| `chrome.storage` | 2 | `local.get` `:124`; `local.set` `:165` |
| `chrome.offscreen` | 2 | `createDocument` `:1791`; `closeDocument` `:1820` |
| `chrome.action` | 2 | `onClicked` `:2668` (guarded by `if (chrome.action && ...)`) |
| `chrome.runtime.onMessage` (offscreen.js) | 1 | `offscreen.js:98` |

**Total: 98 `chrome.*` call sites across 2 files** (`background.js` + `offscreen.js`). All other extension files are pure — zero `chrome.*` calls (they say so in their headers and it holds: `cdp-guard.js`, `command-tab.js`, `dom-act-guard.js`, `dom-page.js`, `owners.js`, `page-kind.js`, `run-limits.js`, `tab-ownership-guard.js`, `tab-state.js`, `url-guard.js`, `whatsapp-guard.js`, `window-lease.js`, `bridge-auth.js`).

---

## 4. The `chrome.debugger` dependency

### Every call site (7 non-comment)

| `file:line` | Call | What it does |
|---|---|---|
| `background.js:187` | `chrome.debugger.sendCommand({ tabId }, method, params)` | `sendTo()` — the base CDP send wrapper |
| `background.js:224` | `chrome.debugger.attach({ tabId }, '1.3')` | `attach()` — attaches CDP 1.3 to a tab |
| `background.js:256` | `chrome.debugger.sendCommand({ tabId }, method, params)` | `enable()` helper inside `attach()` — pins setup calls to the attaching tab |
| `background.js:289` | `chrome.debugger.detach({ tabId })` | `detachOwned()` — detaches on cleanup |
| `background.js:337` | `chrome.debugger.onEvent.addListener(...)` | Captures all CDP events (network, console, screencast, dialogs, fetch pauses) |
| `background.js:383` | `chrome.debugger.onDetach.addListener(...)` | Cleanup when the browser detaches |
| `background.js:771` | `chrome.debugger.sendCommand({ tabId: cmd.tabId }, ...)` | Scoped-protocol `sendTo` — owner-verified CDP send |

### What it attaches to

Individual tabs by `tabId`, using CDP protocol version `'1.3'` (`background.js:224`). On attach, five domains are enabled (`background.js:258-262`): `Runtime.enable`, `Network.enable`, `Page.enable`, `Log.enable`, `DOM.enable`.

### CDP methods sent through the debugger

~50 distinct CDP methods across `Input.*`, `DOM.*`, `Page.*`, `Runtime.*`, `Network.*`, `Emulation.*`, `Fetch.*`, `Accessibility.*`, `Log.*`. The heaviest users:

| CDP method | Call count | Used for |
|---|---|---|
| `Input.dispatchMouseEvent` | ~19 | click, mouse, drag, hover, scroll, humanMove, humanWheel, mouseAt, perform, scopedHover |
| `Input.dispatchKeyEvent` | ~4 | type (human mode), press |
| `DOM.scrollIntoViewIfNeeded` | ~4 | centreOf, perform, drag, scroll |
| `Runtime.callFunctionOn` | ~3 | callOnNode, scopedClick, scopedFill, fill |
| `DOM.resolveNode` | ~3 | callOnNode, scopedClick, scopedFill |
| `DOM.getBoxModel` | ~3 | boxOf, scopedHover, scopedScreenshot |
| `Page.startScreencast` / `Page.stopScreencast` | 2 each | record (frames + video modes) |
| `Network.getCookies` / `Network.setCookie` / `Network.deleteCookies` | 2/1/1 | cookies command |
| `Accessibility.getFullAXTree` / `Accessibility.queryAXTree` | 1 each | snapshot, axSearch |
| `Page.captureScreenshot` | 2 | shot, scopedScreenshot |
| `Page.printToPDF` | 1 | pdf |
| `Fetch.enable` / `Fetch.disable` / `Fetch.fulfillRequest` / `Fetch.continueRequest` | 1 each + event-driven | mock (request interception) |
| `Emulation.setDeviceMetricsOverride` / `Emulation.setEmulatedMedia` / `Emulation.clearDeviceMetricsOverride` | 1/2/1 | env (viewport, colour scheme) |
| `Network.emulateNetworkConditions` | 2 | throttle |
| `Page.addScriptToEvaluateOnNewDocument` / `Page.removeScriptToEvaluateOnNewDocument` | 1 each | inject |
| `Page.handleJavaScriptDialog` | 1 | dialog |
| `Page.navigate` | 1 | navigate |
| `Page.getLayoutMetrics` | 1 | scopedScreenshot |
| `DOM.getNodeForLocation` | 1 | scopedHover hit-test |
| `DOM.setFileInputFiles` | 1 | upload_file |
| `DOM.getDocument` / `DOM.querySelector` / `DOM.describeNode` | 2/1/1 | resolveTarget, axSearch |
| `Input.insertText` | 1 | type (instant mode) |
| `Input.dispatchDragEvent` / `Input.setInterceptDrags` | ~3/2 | drag (HTML5 mode) |
| `Network.getResponseBody` | 1 | body |
| `Runtime.evaluate` | many (via `evaluate()`) | eval, wait_for, scroll position reads, editor_set, storage |
| `Runtime.releaseObject` | 2 | scopedClick/scopedFill cleanup |

### What stops working without `chrome.debugger`

Everything that goes through `send()`/`sendTo()` — which is the majority of the command surface:

| Command | Works without debugger? | Alternative path |
|---|---|---|
| `eval` | **No** | — |
| `cdp` (raw) | **No** | — |
| `navigate` | **No** | `tab_go` with `url` uses `chrome.tabs.update` |
| `snapshot` | **No** | `dom_read` with `mode: 'buttons'` / `'controls'` |
| `screenshot` / `shot` | **No** | — |
| `uid_click` / `uid_fill` / `uid_hover` | **No** | `dom_click` / `dom_fill` / `dom_key` |
| `act` / `click` / `fill` | **No** | `dom_click` / `dom_fill` |
| `find` | **No** | `dom_read` mode `buttons` |
| `scroll` | **No** | `dom_scroll` |
| `drag` | **No** | — |
| `mouse` | **No** | — |
| `network` | **No** | — |
| `body` | **No** | — |
| `console` | **No** | — |
| `env` (viewport/emulation) | **No** | — |
| `pdf` | **No** | — |
| `cookies` | **No** | — |
| `storage` | **No** | — |
| `throttle` | **No** | — |
| `mock` | **No** | — |
| `inject` | **No** | — |
| `record` (frames + video) | **No** | — |
| `wait_for` | **No** | — |
| `type` | **No** | `dom_fill` |
| `editor_set` | **No** | — |
| `press` | **No** | `dom_key` |
| `dialog` / `last_dialog` | **No** | — |
| `upload_file` | **No** | — |
| `batch` (with CDP steps) | **Partially** | batch of dom_* / tab_* commands only |
| `dom_read` | **Yes** | `chrome.scripting.executeScript` |
| `dom_search` / `dom_type` / `dom_send` / `dom_open_chat` | **Yes** | `chrome.scripting.executeScript` |
| `dom_click` / `dom_fill` / `dom_key` | **Yes** | `chrome.scripting.executeScript` + `dom-page.js` |
| `dom_scroll` / `dom_collect` | **Yes** | `chrome.scripting.executeScript` + `dom-page.js` |
| `tab_go` | **Yes** | `chrome.tabs.update` / `reload` / `goBack` / `goForward` |
| `claim` / `release` / `attach` / `detach` | **Partially** | `attach` needs debugger; the rest use `chrome.tabs`/`chrome.windows` |
| `create_tab` / `close_tab` / `activate_tab` | **Yes** | `chrome.tabs.*` |
| `list_tabs` / `list_windows` / `status` | **Yes** | `chrome.tabs.*` / `chrome.windows.*` |
| `ensure_window` / `new_window` / `close_window` / `tidy_windows` | **Yes** | `chrome.windows.*` |
| `reload_extension` | **Yes** | `chrome.runtime.reload` |

**Bottom line:** without `chrome.debugger`, roughly 30 of ~50 command types stop working entirely. The `dom_*` family (10 commands) and the tab/window management family (~12 commands) survive on `chrome.scripting` + `chrome.tabs` + `chrome.windows`.

---

## 5. Transport: how the extension reaches the bridge

### Connection

| Property | Value | `file:line` |
|---|---|---|
| Protocol | HTTP (not WebSocket) | `background.js:57` — `const BRIDGE = 'http://127.0.0.1:9777'` |
| Host / port | `127.0.0.1:9777` (loopback only) | `background.js:57`; `bridge.go:48-49` |
| Pattern | Long-poll, not WebSocket | `background.js:2560-2630` (`pollLoop`) |
| Auth | HMAC-SHA256 mutual auth per request | `bridge-auth.js` (whole file); `auth.go:28-105` |

### Endpoints used by the extension

| Endpoint | Method | Direction | `file:line` |
|---|---|---|---|
| `/cmd?ack=1&scoped=1` | GET | Extension long-polls for commands | `background.js:2596` |
| `/ack` | POST | Extension confirms it started a command | `background.js:2518` (inside `dispatchPolled`) |
| `/result` | POST | Extension posts the command result | `background.js:2616` (inside `pollLoop`) |
| `/report` | POST | Extension sends event notes (e.g. detach) | `background.js:386` |

### Message shapes

**Command (bridge → extension), legacy:**
```json
{ "id": "<12-hex>", "type": "<command>", "tabId": 123, "agent": "...", ... }
```

**Command (bridge → extension), scoped protocol `handcium.scoped.v1`:**
```json
{ "id": "<12-hex>", "lease": 42, "type": "handcium.scoped.v1",
  "command": { "type": "...", "agent": "...", "requireOwner": true, ... } }
```
(`background.js:2380-2490` — `scopedCommand()` validates the envelope)

**Result (extension → bridge):**
```json
{ "id": "<12-hex>", "ok": true,  "result": { ... } }
{ "id": "<12-hex>", "ok": false, "error": "..." }
```
Scoped results also carry `lease` and `scopedProtocol`. (`background.js:2510-2550` — `dispatchPolled`)

**Auth headers (every request):**
- `X-Bridge-Nonce` — 128-bit random hex, single-use
- `X-Bridge-Timestamp` — unix seconds, ±60s skew allowed
- `X-Bridge-Sig` — HMAC-SHA256 over `req\n<METHOD>\n<path>\n<timestamp>\n<nonce>`

Response carries `X-Bridge-Sig` = HMAC-SHA256 over `resp\n<nonce>\n<rawBody>`. The raw token is never sent on the wire. (`bridge-auth.js:48-135`; `auth.go:28-105`)

### Owner / tab claims

| Mechanism | Type | `file:line` |
|---|---|---|
| `ownedTabs` | `Set<tabId>` — union of all tabs this extension opened | `background.js:94` |
| `owners` | `Map<tabId, agentId>` — who may release which tab | `background.js:99` |
| `ownedWindows` | `Set<windowId>` — windows this extension created | `background.js:108` |
| `windowOwners` | `Map<windowId, agentId>` — which agent leases which window | `background.js:114` |
| `lastTabFor` | `Map<agentId, tabId>` — each agent's last named tab | `background.js:89` |
| `attached` | `Map<tabId, true>` — tabs holding a debugger right now | `background.js:82` |
| `tabStates` | `Map<tabId, {net, consoleLog, mockRules, ...}>` — per-tab CDP capture | `background.js:176` |
| `agent` field on every command | string — caller identity | throughout `run()` |
| `requireOwner: true` | boolean — scoped/verified path | throughout `run()` |

Persistence: `ownedTabs` and `ownedWindows` are persisted to `chrome.storage.local` (`background.js:124-165`). `owners` and `windowOwners` are deliberately **not** persisted — they die with the worker (`owners.js:16-17`).

---

## 6. Multi-tab and multi-worker logic

### Where the code assumes one service worker

| Assumption | `file:line` | What happens |
|---|---|---|
| `attachedTabId` — a single "current tab" for legacy commands | `background.js:83` | Legacy commands that name no tab resolve here. With two workers, each has its own `attachedTabId`. |
| `lastTabId` — "most recently attached" fallback | `background.js:84` | Callers with no agent identity fall back to this. |
| `polling` flag — only one poll loop may run | `background.js:2555` | `if (polling) return;` — a second loop would split commands. |
| `screencast` / `videoActive` — worker-global singletons | `background.js:177-178` | One screencast per worker, not per tab. |
| `pointerAt` — worker-global pointer position | `background.js:505` | Human-mouse motion state is per-worker, not per-tab. |
| Dia runs **multiple** service workers simultaneously | `background.js:227-240` | `attach()` catches "Another debugger is already attached" and **adopts** the attachment instead of failing. Comment at `:227` says this was measured 2 Dec 2026. |

### Where tab attribution happens

| Mechanism | `file:line` | Purpose |
|---|---|---|
| `resolveCommandTab()` | `command-tab.js:30-64` | Routes an unnamed command to the caller's own last tab, never another agent's. Called at `background.js:750`. |
| `lastTabFor` map | `background.js:89` | Per-agent last-tab memory. Set on `claim` (`:873`), `attach` (`:1165`), `create_tab` (`:1219`). |
| `owners` map + `ownsLiveTab()` | `owners.js:38-41`; used at `background.js:274` | Proves a tab belongs to this agent before any scoped operation. |
| `tabStates` keyed by `tabId` | `tab-state.js:15-176`; `background.js:176` | Per-tab network/console/mock/dialog state so concurrent tabs don't leak into each other. |
| `scopedSnapshots` keyed by `tabId` | `background.js:10` | Per-tab snapshot registry for `uid_*` commands. |
| `requireSnapshotNode()` | `background.js:2244-2250` | Verifies a `backendNodeId` belongs to the current snapshot of this tab and this agent. |
| `TAB_AGNOSTIC` set | `background.js:656-662` | Commands that never need a tab (status, list_tabs, claim, release, window tools, dom_* tools). |
| `verifyOwner` flag | `background.js:731-733` | When `cmd.requireOwner === true`, every tab-touching operation re-verifies ownership. |
| Window allocation lock | `background.js:118-123` | `withWindowAllocLock()` serializes window creation so two helpers can't both pass the cap check. |
| `planAgentWindow()` | `window-lease.js:134-153` | Cap of 2 live leased windows per worker; per-agent reuse. |

---

## 7. Firefox blockers and Safari blockers, ranked by effort

### Firefox

| Rank | Blocker | `file:line` | What breaks | Effort |
|---|---|---|---|---|
| 1 | **`chrome.debugger` does not exist in Firefox.** No equivalent of the Chrome DevTools Protocol debugger API for extensions. | `manifest.json:7`; `background.js:187,224,256,289,337,383,771` | ~30 of ~50 command types (see section 4 table) | **Very high.** No polyfill. Would need Marionette, a native messaging host, or a fundamentally different automation strategy. |
| 2 | **`chrome.offscreen` does not exist in Firefox.** No offscreen documents API in Firefox MV3. | `manifest.json:11`; `background.js:1791,1820`; `offscreen.js` (entire); `offscreen.html` | Video recording (`record` mode `video`) — the canvas + MediaRecorder muxer has nowhere to run | **High.** Record in a hidden tab instead, or drop video mode. |
| 3 | **Service worker as ES module (`"type": "module"`).** Firefox MV3 service worker support has historically been incomplete; module-type workers especially. | `manifest.json:24` | The entire background worker may not start | **Medium.** Could fall back to a non-module background script with bundled imports, but loses the clean multi-file structure. |
| 4 | **`chrome.scripting.executeScript` with `files:` and `world:`.** Firefox supports `chrome.scripting` but with behavioural differences in isolated worlds and timing. | `background.js:692,693,1898,1973,1998,2025,2026,2047,2048` | All `dom_*` commands (the debugger-free path) | **Medium.** Likely works with testing and minor adjustments; the `dom-page.js` injection pattern may need changes. |
| 5 | **Long-polling `fetch` to `http://127.0.0.1:9777` from a service worker.** Firefox may treat loopback fetch from extensions differently; CORS and mixed-content rules vary. | `background.js:57,2596`; `manifest.json:15` | The entire command channel | **Medium.** May need `browser.runtime.sendNativeMessage` or a different transport. |
| 6 | **`chrome.alarms` with `periodInMinutes: 1`.** Firefox's minimum alarm period may differ. | `background.js:2666` | Worker keepalive — the worker may be suspended and stop polling | **Low.** Increase the period or use a different keepalive. |
| 7 | **`chrome.action.onClicked`.** Supported in Firefox but the action API shape differs slightly. | `background.js:2668` | One of several wake triggers (non-critical — other triggers exist) | **Low.** |

### Safari

| Rank | Blocker | `file:line` | What breaks | Effort |
|---|---|---|---|---|
| 1 | **`chrome.debugger` does not exist in Safari.** Safari Web Extensions have no CDP debugger API at all. This is the same wall as Firefox but with no workaround path either. | `manifest.json:7`; `background.js:187,224,256,289,337,383,771` | ~30 of ~50 command types (see section 4 table) | **Very high.** Safari has no remote debugging protocol exposed to extensions. Would need a completely different architecture (e.g. Safari App Extensions with native code, or JavaScript injection via `chrome.scripting` only). |
| 2 | **`chrome.offscreen` does not exist in Safari.** | `manifest.json:11`; `background.js:1791,1820`; `offscreen.js` | Video recording | **High.** Same as Firefox — hidden tab or drop the feature. |
| 3 | **Service workers in Safari are heavily restricted.** Safari may suspend or terminate them aggressively; long-running poll loops are unreliable. | `manifest.json:22-24`; `background.js:2560-2677` (poll loop + heartbeat) | The entire command channel — the long-poll may be killed | **High.** Safari's extension lifecycle is fundamentally different; may need a persistent background page (MV2-style) which Safari may not support either. |
| 4 | **`chrome.scripting.executeScript`.** Safari has partial support; `files:` and `world: 'ISOLATED'` behaviour differs. | `background.js:692,693,1898,1973,1998,2025,2026,2047,2048` | All `dom_*` commands | **Medium-High.** Needs testing; may work for simple cases. |
| 5 | **Loopback `fetch` from a Safari extension.** Safari extensions have stricter network entitlements; `http://127.0.0.1` may require special permission. | `background.js:57`; `manifest.json:15` | The entire command channel | **High.** May need App Store entitlement changes or a native messaging host. |
| 6 | **`chrome.alarms`.** Safari's support is limited; minimum periods and reliability vary. | `background.js:2666-2667` | Worker keepalive | **Medium.** |
| 7 | **`chrome.tabs.goBack` / `chrome.tabs.goForward`.** Not supported in Safari. | `background.js:1252-1253` | `tab_go` with `action: 'back'` / `'forward'` | **Low.** Small surface; could be dropped or emulated. |
| 8 | **`chrome.windows.create` with `focused: false`.** Safari may not support unfocused window creation. | `background.js:896,913,950,977,1200` | Background window creation for agents | **Medium.** Agents' windows may steal focus. |

### Summary: the debugger wall

Both Firefox and Safari lack `chrome.debugger`. This is not a porting problem — it is an architecture problem. The extension has two distinct halves:

- **The CDP half** (~30 commands, all of `send()`/`sendTo()`): screenshots, element interaction via accessibility tree, network capture, console capture, cookie access, request mocking, screencast, PDF, emulation, raw eval. **No path to Firefox or Safari without a ground-up redesign.**
- **The scripting half** (~22 commands, all of `chrome.scripting` + `chrome.tabs` + `chrome.windows`): DOM reads, DOM clicks/fills/keys, scrolling, list collection, tab navigation, tab/window lifecycle, ownership and leasing. **This half is the portable core** — it uses standard extension APIs that both Firefox and Safari at least partially support.

Any cross-browser plan that does not start from "the CDP half stays Chromium-only" is planning against reality.

---

## 8. What is already portable — needs no change at all

These files have **zero** `chrome.*` or `browser.*` calls. They are pure logic, DOM code, or Web Crypto, and run identically in any browser or in Bun tests:

| File | Lines | What it is | Why it's portable |
|---|---|---|---|
| `cdp-guard.js` | 107 | CDP method allowlist + cookie domain guards | Pure functions, no browser APIs |
| `command-tab.js` | 64 | Command-to-tab resolution logic | Pure functions, takes a `Map` and a predicate |
| `dom-act-guard.js` | 88 | DOM act refusal rules, send-button detection regexes | Pure functions + regexes |
| `dom-page.js` | 360 | In-page DOM actor (click, fill, key, scroll, collect) | Runs in page context via `executeScript`; uses only standard DOM APIs. Already designed to load as a classic script in any environment. |
| `owners.js` | 153 | Tab ownership map operations | Pure functions on `Map`/`Set` |
| `page-kind.js` | 119 | URL classification (web / ours / blank / other) | Pure regex + string functions |
| `run-limits.js` | 81 | Command timeout calculations | Pure functions + `Promise.race` |
| `tab-ownership-guard.js` | 69 | Attach/read refusal rules, sensitive-input redaction | Pure functions |
| `tab-state.js` | 176 | Per-tab CDP event state machine | Pure functions on `Map`; uses `btoa` (available everywhere) |
| `url-guard.js` | 84 | URL validation for navigation/attach/listing | Pure functions + `URL` constructor |
| `whatsapp-guard.js` | 103 | WhatsApp-specific refusal rules | Pure functions + regexes |
| `window-lease.js` | 277 | Window lease decision logic | Pure functions; the one function that touches the browser (`releaseWindow`) takes `chromeApi` as a parameter, so it works with any API-shaped object |
| `bridge-auth.js` | 135 | HMAC-SHA256 mutual auth | Uses only Web Crypto (`crypto.subtle`) — a W3C standard available in all modern browsers |
| `shell.html` | 12 | Placeholder page for agent windows | Static HTML, zero dependencies |

**Also portable (the protocol, not the code):**
- The HMAC-SHA256 auth scheme (`bridge-auth.js` ↔ `auth.go`) — standard Web Crypto on both sides
- The command/result JSON message shapes
- The long-poll pattern itself (HTTP GET/POST to loopback)
- The ownership model (agent identity, tab claims, window leases) — the *logic* is pure; only the storage backend (`chrome.storage.local`) is Chromium-specific
- The scoped protocol envelope (`handcium.scoped.v1`) — JSON validation logic in `scopedCommand()` is pure except for the `Symbol` marker

**What is NOT portable (the Chromium-specific core):**
- `background.js` in its entirety — every section touches `chrome.*` APIs
- `offscreen.js` + `offscreen.html` — `chrome.offscreen` + `chrome.runtime.onMessage`
- `manifest.json` — the `debugger` and `offscreen` permissions are Chromium-only

---

## Stop — summary table

| Metric | Value |
|---|---|
| Files read (extension) | 19 files, 4,729 lines |
| Files read (bridge + ops) | 7 files, 3,679 lines (3 test files read by header only) |
| Total `chrome.*` API call sites | 98 (across `background.js` + `offscreen.js`) |
| `chrome.debugger` call sites | 7 (non-comment) |
| Distinct CDP methods used | ~50 |
| Commands that need `chrome.debugger` | ~30 of ~50 |
| Commands that survive without it | ~22 (the `dom_*` + tab/window management families) |
| Pure / portable files | 14 of 19 extension files (74%) |

### Ranked blocker list

| Rank | Browser | Blocker | Effort |
|---|---|---|---|
| 1 | Both | `chrome.debugger` absent — kills ~30 commands | Very high (architecture change) |
| 2 | Both | `chrome.offscreen` absent — kills video recording | High |
| 3 | Safari | Service worker restrictions — may kill the poll loop | High |
| 4 | Safari | Loopback fetch entitlements — may kill the command channel | High |
| 5 | Firefox | Module service worker support | Medium |
| 6 | Both | `chrome.scripting.executeScript` behavioural differences | Medium |
| 7 | Firefox | Loopback fetch from service worker | Medium |
| 8 | Safari | `chrome.scripting` partial support | Medium-High |
| 9 | Safari | `chrome.windows.create({focused:false})` | Medium |
| 10 | Both | `chrome.alarms` minimum period | Low-Medium |
| 11 | Safari | `chrome.tabs.goBack/goForward` | Low |
| 12 | Firefox | `chrome.action.onClicked` shape | Low |
