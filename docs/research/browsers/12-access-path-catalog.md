# 12 — Per-browser access-path catalog for the Handcium agent adapter

Date: 2026-12-18 (IST). Mode: read-only research, one working pass. No code changes.
Scope: name every concrete access path the Handcium agent adapter (`handcium agent`, the ACP/T3 Code half) could use to drive each row of `docs/research/browsers/01-engine-matrix.md` (50 rows), with limits, setup cost and user-visible friction.

## Inputs read (built on, not re-proved)

- `docs/research/browsers/01-engine-matrix.md` — 50-row engine/browser matrix, including tiering (FULL / FULL* / LIMITED / WATCH ONLY) and the stated inference rule (undocumented Chromium/Gecko fork cells are engine-inherited). Source of row identities, engine families, and already-judged "what a driver can do" cells. (file: `docs/research/browsers/01-engine-matrix.md:1-231`)
- `docs/research/browsers/07-skydive-class.md` — read for context only; no access-path claims reused. (`docs/research/browsers/07-skydive-class.md:1`)
- `extension/manifest.json` — actual shipped surface: MV3 `debugger` + `tabs` + `alarms` + `storage` + `offscreen` + `scripting`; host permissions `http://127.0.0.1:9777/*`, `https://*/*`, `http://*/*`; service worker `background.js`. (`extension/manifest.json:1-26`)
- `extension/background.js` — actual command channel: long-polls local bridge `http://127.0.0.1:9777`, executes commands against a live tab via `chrome.debugger` (CDP 1.3). Command list includes `status/list_tabs/attach/detach/eval/cdp/navigate/snapshot/click/fill/.../claim/release/...`. (`extension/background.js:19-57`, `:96-115`)
- `extension/bridge-auth.js` — per-request HMAC-SHA256 mutual auth to loopback bridge; raw token not sent on wire. (`extension/bridge-auth.js:1-40`)
- `extension/url-guard.js` — web-only navigation/list/attach boundary: http/https (+ our shell/about:blank for attach); `file:` only behind explicit opt-in. (`extension/url-guard.js:1-88`)
- `extension/tab-ownership-guard.js` — refuses to drive tabs not opened by extension unless `force:true` named by owner; `dom_read` web-pages only. (`extension/tab-ownership-guard.js:18-45`)
- `extension/cdp-guard.js` — fail-closed allowlist of tab-scoped CDP methods (`DOM/CSS/Page/Runtime/Input/Network.emulate/Emulation.*` subset); blocks dangerous domains/methods (Storage.*, Browser.*, Target.*, Fetch.*, Network.getAllCookies, etc.). (`extension/cdp-guard.js:1-59`)
- Missing-but-briefed inputs: `docs/research/browsers/02-cross-browser-apis.md` and `docs/research/browsers/05-current-extension.md` do not exist in this repo at the expected paths (checked 2026-12-18). Where the brief asked to build on them, this report builds on the matrix + actual extension code instead and notes the gap.

## Access-path legend (what "can reach" means)

Levels used per browser row x path (maps to brief's (a)-(e)):

- **(a) Full driving, user's running session** — attach/control the browser/profile the user already has open, with page driving (navigate/eval/input/network/DOM as supported).
- **(b) Full driving, launched session** — full page driving only in a browser/process/session the driver/agent launches (or explicitly starts with a debug/automation flag). User's existing tabs/state not attached.
- **(c) DOM-only content scripts / extension page access** — read/write DOM / inject scripts through extension content-script APIs; no CDP/debugger domains, no raw network interception/body capture beyond web APIs.
- **(d) OS-level pixels/AX/synthetic input only** — accessibility tree, screenshots, AppleScript/UI scripting, adb/uiautomator input; no in-page protocol.
- **(e) Nothing practical** — no supported third-party path.

"Cost / friction" shorthand: **none** (normal install), **low** (install extension / enable developer mode), **med** (relaunch with flag, enable DevTools/automation switch, port forward), **high** (admin enable, paid driver/key, per-app build hook, provisioning profile), **blocked** (policy/architecture prevents).

## Path catalog

### P1. Extension `chrome.debugger` -> local bridge loopback (Handcium's current path)

- Mechanism: MV3 extension uses `chrome.debugger` (CDP) and a loopback bridge (`http://127.0.0.1:9777`) for commands; bridge is HMAC-authenticated. Evidence: `extension/manifest.json:6-18` (`debugger`, host `http://127.0.0.1:9777/*`), `extension/background.js:19-43` (CDP 1.3 via `chrome.debugger`, command channel), `extension/bridge-auth.js:1-8`.
- Capability ceiling (current implementation): tab-scoped CDP subset allowlisted (`extension/cdp-guard.js:8-33`) plus DOM/content-script actions guarded by ownership/url (`extension/tab-ownership-guard.js:18-45`, `extension/url-guard.js:60-88`).
- Reach: **(a)** on browsers exposing `chrome.debugger` to extensions in the user's running profile; **(c)**-only where extension APIs exist but debugger namespace does not; **(e)** where extension/debugger unavailable.
- Friction: install extension + grant debugger/site access; one debugger client per tab (Chrome debugger API semantics); local bridge process running on 9777. Chrome warns users during debugger attachment and requires user dismissal by Cancel (ends session) per Chrome debugger API docs. https://developer.chrome.com/docs/extensions/reference/api/debugger
- Cross-browser limit: `chrome.debugger` is Chromium-specific (not a WebExtensions standard namespace). Matrix rule / evidence: `docs/research/browsers/01-engine-matrix.md:79` ("not a standardised WebExtensions namespace; MDN browser-compat-data has no `debugger` file"), `:95-96` (Firefox no equivalent).

### P2. CDP direct: `--remote-debugging-port` / DevTools socket attach

- Mechanism: start browser/runtime with remote debugging port (or equivalent) and connect a CDP client over WebSocket/HTTP debugging endpoint; for Android WebView use `adb forward` to devtools socket.
- Reach: **(b)** for processes launched with a debug port / debuggable runtime; **(a)** only when an already-running browser exposes an attachable debugging endpoint *without relaunch* (rare and increasingly restricted for normal Chrome profiles; see limits).
- Friction: med/high. Requires relaunch with flag or app launch hook; port discovery; origin/allowlist handling for WebSocket clients on QtWebEngine (`--remote-allow-origins`) (`docs/research/browsers/01-engine-matrix.md:137,200`); Android needs adb/USB debugging (`:69,200`). User sees browser launched in debug mode / automation context.
- Limits: Chromium-family normal desktop browsers generally require launching with remote debugging enabled; Handcium's current design uses extension debugger for running user sessions instead (`:178-201`). Embedded runtimes (WebView2/Electron/CEF/QtWebEngine/Android WebView) are drivable this way when we control launch (`:140-151,196-201`).

### P3. WebDriver BiDi / Marionette (Firefox family)

- Mechanism: WebDriver BiDi (W3C) and Marionette drive Firefox; BiDi is the supported automation protocol. Firefox 141 removed CDP; 140 ESR could opt into CDP only. Evidence: `docs/research/browsers/01-engine-matrix.md:97-98`; MDN Firefox 141 release notes "Removed the experimental CDP (Chrome DevTools Protocol) implementation from Firefox" / removed `remote.active-protocols`. https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/141
- Reach: **(b)** launched session only (driver starts/controls a Firefox instance). Not **(a)** for the user's already-running everyday profile/session.
- Friction: med. Needs geckodriver/Marionette-capable launch, automation profile/session; no install of Handcium debugger extension path. For ESR 140 only, CDP opt-in was temporary/obsolete after 141 (`01-engine-matrix.md:97,172`).
- Limits: no `chrome.debugger` equivalent; extension can do DOM/content-script work but not protocol attach (`:95-103`).

### P4. Safari `safaridriver` + WebDriver / optional MCP transport; AppleScript JS from Apple Events

- Mechanism A (`safaridriver`): Apple's WebDriver launches a Safari session; requires Develop > Allow Remote Automation and one-time `safaridriver --enable` (admin/password). Evidence: `docs/research/browsers/01-engine-matrix.md:115` (citing WebKit blog), `:209`.
- Mechanism B (AppleScript JS): "Allow JavaScript from Apple Events" enables running JS in current page via AppleScript. Evidence: `docs/research/browsers/01-engine-matrix.md:115` citing Apple developer settings.
- Mechanism C (safaridriver MCP transport): local tool exposes `--mcp` "Run as an MCP (Model Context Protocol) server using stdio transport. Reads JSON-RPC from stdin, writes to stdout." (local evidence: `safaridriver --help`, macOS system tool, observed 2026-12-18). This is a transport/interface mode for safaridriver automation, not evidence of attach-to-running-user-session.
- Reach: **(b)** for safaridriver/WebDriver-driven Safari session; **(d)/(limited c-like page JS)** for AppleScript JS on an already-open page (can run JS/read DOM state via script, but not a full CDP-like debugger/network/input protocol; brittle, permission-gated). **No (a) full driving of user's own running session**.
- Friction: med/high. Enable Develop menu settings; `safaridriver --enable` may require admin auth; Apple Events permission prompts possible; AppleScript path is macOS-only and user-visible. Safari 26+ allows web extensions in WebDriver sessions (`01-engine-matrix.md:115,173`) but still launched-session.

### P5. macOS Accessibility API / UI scripting / screencapture (best-effort, undrivable rows)

- Mechanism: OS accessibility tree (`AX*`), UI scripting, screenshot/screencapture, synthetic mouse/keyboard events at OS level. Useful when no in-page debug protocol exists.
- Reach: **(d)** only. Can observe pixels/AX and inject coarse input; cannot reliably get DOM semantics, network bodies, JS runtime handles, or stable selectors across apps/sites.
- Friction: high. Requires Accessibility/Screen Recording/Input Monitoring permissions (user-visible privacy prompts on macOS), app-specific AX quirks, focus/locale fragility. No browser session state API.
- Notes: for Chromium/WebKit apps `AXManualAccessibility`/AX exposure may vary by app state; this is an observation/control aid, not full driving.

### P6. adb forward + uiautomator/scrcpy (Android browsers/WebView)

- Mechanism: `adb forward` to WebView devtools socket gives CDP for debuggable WebViews (`P2`); `uiautomator`/`scrcpy`/adb input provide OS/device-level control and pixels.
- Reach: Android WebView debuggable runtime -> **(b)/(a on-device runtime, but only debuggable app process, not arbitrary user's normal browser tab)** via CDP socket; Android browsers generally -> **(d)** via UIAutomator/scrcpy unless a debug surface is exposed. Normal Chrome Android has no extension/debugger attach path (`01-engine-matrix.md:48,87`).
- Friction: high. USB/Wi-Fi debugging enabled, adb installed, device trust prompt, app must be debuggable for WebView CDP; UI automation brittle.

### P7. WebView2 / CEF / QtWebEngine / Electron / Tauri debug flags

- Mechanism: launch-time debug flags/endpoints: WebView2 `--remote-debugging-port` via `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS`/registry policy; CEF/Electron `--remote-debugging-port`; QtWebEngine `QTWEBENGINE_REMOTE_DEBUGGING` / `--remote-debugging-port`; Tauri uses platform webview driver (`tauri-driver`, Windows/Linux only; macOS no WKWebView driver tool available per Tauri). Evidence: `01-engine-matrix.md:36-37,63-64,66,70,140-151,196-201`.
- Reach: **(b)** only (process we start / app configured to start debuggable). No **(a)** on user's existing non-debug window.
- Friction: med/high. Requires control over launch args/env/policy; app restart; WebView2 policy may be admin-managed; Tauri macOS needs paid third-party driver path per Tauri docs (`:148,209`).

### P8. Native messaging (Chromium vs Firefox) — transport path, not a page-driving path

- Mechanism: extension <-> native host messaging. Chromium uses `allowed_origins` in host manifest; Firefox uses `allowed_extensions`. Paths differ by browser/vendor. Evidence: `01-engine-matrix.md:152-165,218-221`.
- Reach: does not itself provide (a)-(d) page control; it enables an extension/content-script UI to reach a local process. Combined with P1 gives Chromium running-session full driving; combined with P3/P4 content scripts gives **(c)** plus local orchestration.
- Friction: med. Install/register host manifest per browser/user/system; different manifest key/path per family; Safari has no native-messaging API (containing app message handlers only) (`:118,162`). Handcium currently does *not* use native messaging; it uses loopback bridge permission (`01-engine-matrix.md:221`, `extension/manifest.json:16`).

## Per-row x path catalog (all 50 matrix rows)

The table below covers every row in `01-engine-matrix.md` (rows 22-71; 50 data rows). "Family path" summarizes the realistic adapter paths; row notes capture deviations.

| # | Browser / runtime (matrix row) | P1 extension+CDP bridge | P2 CDP direct debug port/socket | P3 BiDi/Marionette | P4 safaridriver/AppleScript | P5 macOS AX/UI/screenshot | P6 adb/uiautomator | P7 embed debug flags | P8 native messaging role | Best reachable level | Setup/friction (best path) |
|---:|---|---|---|---|---|---|---|---|---|---|---|
| 1 | Chrome (`:22`) | **(a)** running session via `chrome.debugger` (MV3). | **(b)** if relaunched with debug port; not normal already-open attach. | n/a | n/a | (d) possible but inferior | Android Chrome: (d) only | n/a | optional alternative to loopback; Chrome uses `allowed_origins` (`:157`) | (a) | low-med: install MV3 ext + debugger/site grant; local bridge on 9777 |
| 2 | Chromium (`:23`) | **(a)** (engine same). | **(b)** launch flag. | n/a | n/a | (d) | n/a | n/a | `allowed_origins` (`:158`) | (a) | low-med |
| 3 | Edge (`:24`) | **(a)** (Chromium). | **(b)** launch flag. | n/a | n/a | (d) | Android Edge: (d) | n/a | Edge paths/keys documented (`:159`, `:84`) | (a) | low-med |
| 4 | Brave (`:25`) | **(a)** engine-inherited. | **(b)** | n/a | n/a | (d) | iOS/Android apps no ext: (d) mobile | n/a | engine-inherited path (`:160`) | (a) desktop | low-med |
| 5 | Arc (`:26`) | **(a)** engine-inherited (macOS). | **(b)** | n/a | n/a | (d) | Arc Search iOS WebKit: (e)/(d) | n/a | not vendor-documented (`:160`) | (a) desktop | low-med |
| 6 | Dia (`:27`) | **(a)** **proven in this repo** (Handcium ships on Dia). | **(b)** | n/a | n/a | (d) | n/a | n/a | not vendor-documented; current design uses loopback not native messaging (`:86,160,221`) | (a) | low: existing path |
| 7 | Vivaldi (`:28`) | **(a)** engine-inherited. | **(b)** | n/a | n/a | (d) | mobile no ext: (d) | n/a | not vendor-documented (`:160`) | (a) desktop | low-med |
| 8 | Opera (`:29`) | **(a)** engine-inherited, but MV3 status contested (`:170`). | **(b)** | n/a | n/a | (d) | mobile no ext: (d) | n/a | not vendor-documented | (a) likely; verify MV3 on current build | med (store/build verification) |
| 9 | Opera GX (`:30`) | **(a)** engine-inherited. | **(b)** | n/a | n/a | (d) | n/a | n/a | not vendor-documented | (a) | low-med |
| 10 | Yandex Browser (`:31`) | **(a)** engine-inherited. | **(b)** | n/a | n/a | (d) | mobile apps: (d) | n/a | not vendor-documented | (a) desktop | low-med |
| 11 | Naver Whale (`:32`) | **(a)** engine-inherited. | **(b)** | n/a | n/a | (d) | mobile apps: (d) | n/a | not vendor-documented | (a) desktop | low-med |
| 12 | Ulaa (`:33`) | **(a)** engine-inherited. | **(b)** | n/a | n/a | (d) | mobile: (d) | n/a | not vendor-documented | (a) desktop | low-med |
| 13 | Samsung Internet (`:34`) | **(c)/(e)** no debugger documented; curated DOM-level subset only. | No documented CDP attach. | n/a | n/a | n/a (Android) | **(d)** via adb/uiautomator | n/a | not documented | (c) limited / (d) OS | high: store-approved extension subset; may lack needed APIs |
| 14 | DuckDuckGo browser (`:35`) | No practical extension/debugger path. | Windows CEF build could be **(b)** only if we control launch; not user-running normal app. | n/a | n/a | (d) macOS | mobile: (d) | CEF only if launched by us | no | (d)/(b rare) | high/blocked for normal use |
| 15 | Electron (`:36`) | Extension surface not for normal apps (DevTools extensions subset, unpacked). | **(b)** via `--remote-debugging-port`. | n/a | n/a | (d) | n/a | **(b)** (is the runtime) | n/a | (b) | med: app must be launched with debug port |
| 16 | CEF (`:37`) | No extension API to embedders. | **(b)** via `--remote-debugging-port`. | n/a | n/a | (d) | n/a | **(b)** | n/a | (b) | med: embedder launch hook |
| 17 | Firefox (`:38`) | **(c)** DOM/content scripts only; no `chrome.debugger`. | CDP removed in 141 (not usable). | **(b)** BiDi/Marionette launched session. | n/a | (d) | Android Firefox: (d) | n/a | `allowed_extensions` (`:161`); useful for content-script bridge | (c) running session / (b) launched | med: BiDi driver for full; low-med extension for DOM-only |
| 18 | Firefox ESR (`:39`) | **(c)** only. | 140 ESR could opt into CDP (legacy, transitional) — **(b)** at best; not 141+. | **(b)** BiDi/Marionette. | n/a | (d) | n/a | n/a | `allowed_extensions` | (c)/(b) | med; ESR 140 exception is version-bound (`:172`) |
| 19 | Tor Browser (`:40`) | Technically Gecko extension surface exists but strongly discouraged / not supported. | No supported path. | No supported automation path. | n/a | (d) only at OS level (harms threat model) | Android: (d) | n/a | not supported | (e)/(d) OS-only, not recommended | blocked by policy/threat model |
| 20 | LibreWolf (`:41`) | **(c)** engine-inherited. | no | **(b)** BiDi/Marionette. | n/a | (d) | n/a | n/a | `allowed_extensions` engine-inherited | (c)/(b) | med |
| 21 | Waterfox (`:42`) | **(c)** engine-inherited. | no | **(b)** BiDi/Marionette. | n/a | (d) | Android: (d) | n/a | `allowed_extensions` | (c)/(b) | med |
| 22 | Floorp (`:43`) | **(c)** engine-inherited. | no | **(b)** BiDi/Marionette. | n/a | (d) | n/a | n/a | `allowed_extensions` | (c)/(b) | med |
| 23 | Zen (`:44`) | **(c)** engine-inherited. | no | **(b)** BiDi/Marionette. | n/a | (d) | n/a | n/a | `allowed_extensions` | (c)/(b) | med |
| 24 | Mullvad Browser (`:45`) | **(c)** engine-inherited (hardened defaults may constrain). | no | **(b)** BiDi/Marionette. | n/a | (d) | n/a | n/a | `allowed_extensions` | (c)/(b) | med/high (hardened) |
| 25 | Safari macOS (`:46`) | **(c)** DOM via Safari Web Extension (app extension packaging); no debugger namespace. | no CDP. | n/a | **(b)** safaridriver launched session; **(d/limited)** AppleScript JS on current page with "Allow JavaScript from Apple Events". | **(d)** AX/UI scripting/screenshot. | n/a | n/a | no native messaging API (`:118,162`) | (c) DOM ext / (b) launched / (d) OS | med-high: Xcode-packaged extension or dev switches/admin enable |
| 26 | Safari iOS/iPadOS (`:47`) | **(c)** limited web extension capability (Safari extension point) but no debugger; on-device no safaridriver. | no. | n/a | no safaridriver on device. | no macOS AX; device UI automation via XCUITest only in test context (**high/blocked for normal use**). | **(d)** limited via XCUITest/WebDriverAgent in dev provisioning. | n/a | containing-app handlers only | (c) limited / (d) test harness only | high/blocked |
| 27 | Chrome iOS (`:48`) | none. | no. | n/a | n/a | n/a | (d) only via device automation | n/a | no | (e)/(d) | blocked by iOS WebKit rule |
| 28 | Firefox iOS (`:49`) | none. | no. | n/a | n/a | n/a | (d) | n/a | no | (e)/(d) | blocked |
| 29 | Edge iOS (`:50`) | none. | no. | n/a | n/a | n/a | (d) | n/a | no | (e)/(d) | blocked |
| 30 | Other iOS browsers (`:51`) | none (only Safari exposes extension point). | no. | n/a | n/a | n/a | (d) | n/a | no | (e)/(d) | blocked |
| 31 | Orion (`:52`) | **(c)** DOM; `debugger` namespace not registered per Kagi coverage (matrix cites). | no. | n/a | n/a | (d) macOS | iOS: (d) | n/a | containing-app handlers | (c) | med: extension support partial (~70% APIs per matrix) |
| 32 | SigmaOS (`:53`) | **(c)** DOM-only (WebKit; extensions claimed but no debug protocol documented). | no documented. | n/a | n/a | (d) | n/a | n/a | not documented | (c) | med/unknown |
| 33 | GNOME Web / Epiphany (`:54`) | **(c)** partial WebExtensions. | no. | n/a | n/a (Linux). | Linux AT-SPI possible (d, platform-specific). | n/a | n/a | no | (c)/(b) launched via WebKitWebDriver | med: WebKitWebDriver launches session |
| 34 | Midori (`:55`) | unknown (engine unverified). | unknown. | unknown. | n/a | (d) | Android: (d) | if Electron build: (b) only if launched by us | no | (e)/(d) until verified | blocked by unknown engine |
| 35 | WebPositive (`:56`) | none. | no. | n/a | n/a | Haiku OS accessibility unknown; (d) at best. | n/a | n/a | no | (e) | blocked |
| 36 | Servo (`:57`) | none. | no (experimental servoshell webdriver only). | n/a | n/a | (d) | n/a | n/a | no | (e)/(b experimental) | blocked/practical no |
| 37 | Ladybird (`:58`) | none shipped. | no. | n/a | n/a | (d) | n/a | n/a | no | (e)/(b launched via WebDriver/DevTools protocol as matrix notes) | blocked/early |
| 38 | Flow (`:59`) | none. | no. | n/a | n/a | embedded TV context only (d). | n/a | n/a | no | (e) | blocked |
| 39 | Pale Moon (`:60`) | not WebExtensions; legacy XUL/overlay model (different API). | no documented. | n/a | n/a | (d) | n/a | n/a | no | (c) only via legacy XUL add-on (high risk/obsolete) | high/blocked for modern extension |
| 40 | Basilisk (`:61`) | legacy XUL only. | no documented. | n/a | n/a | (d) | n/a | n/a | no | (c) legacy only | high/blocked |
| 41 | NetSurf (`:62`) | none. | no. | n/a | n/a | (d) | n/a | n/a | no | (e) | blocked (no JS) |
| 42 | Falkon (`:63`) | no `chrome.*` extension API. | **(b)** via QtWebEngine remote debugging port/env. | n/a | n/a | (d) | n/a | **(b)** QtWebEngine flag | no | (b) | med: launch with debug port |
| 43 | Konqueror (`:64`) | no. | **(b)** via QtWebEngine flag. | n/a | n/a | (d) | n/a | **(b)** | no | (b) | med |
| 44 | Dillo (`:65`) | none. | no. | n/a | n/a | (d) | n/a | n/a | no | (e) | blocked (no JS engine) |
| 45 | WebView2 (`:66`) | none. | **(b)** CDP via `--remote-debugging-port` / `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` or registry policy. | n/a | n/a | (d) | n/a | **(b)** | n/a | (b) | med/high: app/policy launch control |
| 46 | WKWebView (`:67`) | none. | no CDP. | n/a | n/a | (d) macOS/iOS accessibility; inspection for dev. | iOS dev only. | no external driver. | n/a | (d)/(test-only) | high/blocked for third-party runtime |
| 47 | WebKitGTK (`:68`) | none for embedders. | no CDP. | n/a | n/a | Linux AT-SPI (d). | n/a | WebKitWebDriver launched session **(b)** | no | (b) launched / (d) | med: app must allow automation |
| 48 | Android WebView (`:69`) | none. | **(b)** via `adb forward` to WebView devtools socket (debuggable app). | n/a | n/a | n/a | **(d)** uiautomator/scrcpy | (b) debug socket | n/a | (b) debuggable app / (d) | high: adb + debuggable build |
| 49 | Tauri (`:70`) | none. | depends: WebView2/ WebKitGTK backends -> (b) in launched/debuggable context. | n/a | n/a | (d) | mobile: (d) | **(b)** `tauri-driver` Win/Linux; macOS no WKWebView driver tool (paid path noted by matrix). | no | (b) limited/platform-specific | high: platform driver constraints |
| 50 | Neutralino (`:71`) | none. | no documented. | n/a | n/a | (d) | n/a | no documented | no | (d)/(e) | blocked/unknown |

## Key question (from brief): full driving of Firefox-family and Safari users' own running sessions without launching a new one?

**Short answer: No known supported path to full (CDP/debugger-grade) driving of the user's already-running Firefox-family or Safari sessions without launching/owning a debug/automation session. DOM-only or OS-level partial control exists for some cases.**

### Firefox family (rows 17-24, and Firefox iOS row 28)

- No `chrome.debugger` equivalent; extension surface is content scripts / WebExtensions APIs, not DevTools-protocol attach. Evidence: `01-engine-matrix.md:95-96`, `:38`.
- CDP is removed from Firefox 141; 140 ESR only had temporary opt-in. Evidence: MDN Firefox 141 release notes, "Removed the experimental CDP (Chrome DevTools Protocol) implementation from Firefox. With it we also removed the support for the `remote.active-protocols` preference." https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/141 ; matrix `:97,172`.
- WebDriver BiDi / Marionette drive a Firefox instance controlled by the automation session (launched/remote-controlled), not the user's arbitrary already-running personal session. Evidence: matrix `:97-98,209`; MDN/Gecko remote protocols framing (Marionette/WebDriver BiDi are remote control protocols). https://firefox-source-docs.mozilla.org/remote/marionette/index.html
- Therefore running-session reach is **(c)** via extension content scripts + native messaging (`allowed_extensions`) at best; full protocol driving is **(b)** launched session.

### Safari (macOS row 25, iOS row 26)

- Safari Web Extensions have no debugger namespace; Apple ignores unsupported APIs/manifest keys. Evidence: `01-engine-matrix.md:110-114`.
- `safaridriver` requires "Allow Remote Automation" and `safaridriver --enable`, and drives a Safari session (launched/controlled for automation). Evidence: matrix `:115` citing WebKit blog https://webkit.org/blog/6900/webdriver-support-in-safari-10/ and Apple developer settings; matrix `:209`.
- AppleScript "Allow JavaScript from Apple Events" can run JS in the current page (macOS setting) — partial running-session control (**script/DOM-level**) but not full debugger/network/input parity and requires explicit developer setting. Evidence: matrix `:115`.
- Safari 26 added "web extensions in WebDriver" (launched WebDriver session), not attach to an arbitrary running user session. Evidence: matrix `:115,173` citing Safari 26 release notes.

### `safaridriver --mcp` claim (verify/dismiss)

- **Observed locally:** `safaridriver --help` (macOS system binary) includes `--mcp  Run as an MCP (Model Context Protocol) server using stdio transport. Reads JSON-RPC from stdin, writes to stdout.` (command evidence, 2026-12-18).
- **What this proves:** safaridriver exposes an MCP stdio transport mode.
- **What this does NOT prove / is not supported by cited Apple docs read here:** that it can fully drive the user's already-running Safari session without launching/controlling an automation session. The existing matrix note says "recent Safari builds may expose an MCP server through `safaridriver --mcp`. Nothing on Apple's developer documentation read for this brief mentions it..." (`01-engine-matrix.md:230`).
- **Assessment:** claim is **partially true but misleading for this use case**. The `--mcp` mode exists (local tool help). However, based on safaridriver's documented role as WebDriver automation (launches/controls an automation session; requires Allow Remote Automation / enable) and absence of Apple documentation showing running-session attach, it should be treated as **a transport for safaridriver/WebDriver-controlled sessions, not a path to full driving of the user's own running Safari session**. Dismissed as a running-session full-drive path; retained as an implementation note for future Safari launched-session automation.

## Practical implications for the Handcium adapter

1. **Keep P1 (MV3 `chrome.debugger` + loopback bridge) as the primary "user's running browser" path** for the 12 FULL rows (Chrome-family). It is the only path giving (a) with current product shape and is already proven on Dia (`01-engine-matrix.md:182-195`, `extension/manifest.json`, `background.js`).
2. **Firefox/Safari running-session "full drive" is not available; plan split-tier:** (c) extension content-script DOM adapter for user-running sessions (limited) + (b) launched automation sessions (BiDi/Marionette for Firefox; safaridriver for Safari) where full control is required.
3. **Native messaging becomes relevant only for non-loopback extension bridges** (Firefox/Safari extension contexts where loopback/page fetch model differs). Current Handcium loopback model is Chromium-portable but not sufficient as a cross-family bridge contract (`01-engine-matrix.md:221`).
4. **Embedded runtimes need launch control (P2/P7), not extension install.** Treat Electron/CEF/WebView2/Android WebView/QtWebEngine as "bring your debug port / debug build" integrations.
5. **OS AX/UI automation (P5/P6 uiautomator) is fallback-only** for WATCH ONLY / undrivable rows; expect low reliability and high permission friction.

## Gaps / not verified (honest)

- `docs/research/browsers/02-cross-browser-apis.md` and `docs/research/browsers/05-current-extension.md` referenced by brief were not present; report used matrix + extension code.
- No live per-browser runtime tests were run (no attach attempts to non-Dia browsers). Rows for undocumented Chromium/Gecko forks remain engine-inherited per matrix rule (`01-engine-matrix.md:14`).
- Opera MV3 status remains contested (matrix `:170`); not re-tested.
- Midori engine remains unverified (matrix `:55,225`).
- Safari `--mcp` was verified only as local CLI help text; no Apple doc page text was readable through the JS-rendered developer.apple.com shell in this pass, and no running-session attach test was performed.
- Exact attach-to-already-running Chrome/Chromium profile behavior under current Chrome security policies (debug port restrictions/user-data-dir constraints) was not live-tested; treated as generally requiring launch/debug configuration for P2 and using P1 for running-session attach.
- Android/iOS real-device behavior not tested; Android WebView CDP path is based on Chrome DevTools/Android docs as cited by matrix (`:69`).
- No measurement of BiDi/Marionette capability parity vs Handcium's current CDP command set.

## Receipt index (non-matrix)

- Chrome debugger extension API (permissions, targets, attach model): https://developer.chrome.com/docs/extensions/reference/api/debugger
- Firefox 141 removed CDP / removed `remote.active-protocols`: https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/141
- Marionette/remote protocol docs (Firefox): https://firefox-source-docs.mozilla.org/remote/marionette/index.html
- WebKit WebDriver in Safari (safaridriver enable/automation session): https://webkit.org/blog/6900/webdriver-support-in-safari-10/
- WebKit inspection in apps (`inspectable`, not third-party browser attach): https://webkit.org/blog/13936/enabling-the-inspection-of-web-content-in-apps/
- Local tool evidence (safaridriver MCP flag): `safaridriver --help` (macOS, 2026-12-18) shows `--mcp` stdio transport.
