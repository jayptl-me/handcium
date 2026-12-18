# B10 — Agent-adapter browser-assumption audit (2026-12-18)

Read-only audit for the multi-browser plan. No code changed, no browser run, no build.
Paths are relative to the `handcium` repo root. Every claim below carries a `file:line`
or a primary-source URL.

## Verdict

The Go agent package is built around injected seams and holds no browser API itself
(`handcium/agent/agent.go:59`, `:63`, `:85-86`), but every seam is wired to one concrete
implementation: the Dia/Chromium bridge (`cmd/handcium/wire.go:20`, `:101-205`, `:366`;
`handcium/tabdriver/tabdriver.go:1`). The four site adapters are plain page-JavaScript data
(`handcium/sites/sites.go:15-32`, `:126-131`), yet the turn and model-switch flows reach that
page through `chrome.debugger`-backed CDP input — `Input.insertText`, `Input.dispatchKeyEvent`,
`Input.dispatchMouseEvent`, `Page.reload` (`extension/background.js:2442`,
`handcium/tabdriver/tabdriver.go:281-294`, `handcium/turn/turn.go:634`, `:661`, `:925`,
`handcium/models/switch.go:220`, `:231`). Firefox and Safari have no `chrome.debugger`
namespace and Safari has no host-based native messaging, so attach, model switching, typing
and the loopback long-poll have no substitute in the shipped agent path. The debugger-free
commands that do exist are themselves Chromium-`scripting`-shaped (`extension/background.js:1884-1890`,
`:1965`, `:2073`) and the browser capability research rates that tier as needing a second
action model (`docs/research/browsers/01-engine-matrix.md:208`).

---

## 1. Where the browser to drive is chosen or assumed

| Touch point | What the code does | Receipt |
|---|---|---|
| Agent seam, not a browser selector | `Server.Driver` / `DriverForOwner` are injected interfaces; `EnsureBridge` is an injected hook. No browser name, binary path or profile is stored in the agent. | `handcium/agent/agent.go:59`, `:63`, `:85-86` |
| Single concrete driver | The seam is wired to `tabdriver`; `driverWrap` translates turn calls into owner-scoped bridge commands. | `cmd/handcium/wire.go:20`, `:101-205`, `:366` |
| Driver self-description | Package comment: "our side of the Dia bridge: own a tab and talk to it". | `handcium/tabdriver/tabdriver.go:1` |
| Browser binary / app path | `wakeDia()` stats `/Applications/Dia.app` and runs `open -a Dia`, gated on `HANDCIUM_WAKE` (legacy `DIA_WAKE`). This is the only browser executable path in the audited code. | `internal/mcpserver/server.go:406-418` |
| Profile dir | No `DiaProfile`, `--user-data-dir`, or profile path exists in any audited file; the only browser path is the app path above. Commands open tabs in the already-running browser. | grep for `DiaProfile`, `user-data-dir`, `profile-dir` over `*.go`/`*.js`/`*.json`: no hits; `cmd/handcium/models.go:59`, `cmd/handcium/wire.go:154-158` |
| Manifest copy names the browser | Extension description: "Drive the Dia browser you already have open". | `extension/manifest.json:5` |
| Bridge copy names the browser | Package header "local half of the Dia bridge"; startup line "extension must be loaded in Dia". | `internal/bridge/bridge.go:2`, `:1381` |
| Config namespace is legacy-Dia | Env reads use `HANDCIUM_*` with `DIA_*` fallback; `DIA_SITE`, `DIA_BRIDGE`, `DIA_WAKE`, `DIA_BRIDGE_URL`, `DIA_SITES` all remain readable. | `internal/envcompat/envcompat.go:1-5`, `:23-34`; `handcium/agent/agent.go:9`; `handcium/agent/state.go:456-458`; `handcium/sites/sites.go:134` |
| Operator-facing recovery copy | "Open Dia, check the Handcium extension is loaded, and that nothing else took port 9777"; "Open Dia on a chatgpt.com tab…"; "Dia must be open with the extension loaded"; "it is a click in Dia (`chrome://extensions`, Developer mode, Load unpacked)". | `handcium/agent/prompt.go:53`, `:401`; `internal/setuptools/register.go:1178`, `:1184` |
| Fixed bridge address | `Host = 127.0.0.1`, `Port = 9777`, `Base = http://127.0.0.1:9777`; client default and extension poll use the same literal; the manifest pins the host permission to that port. | `internal/bridge/bridge.go:51-53`; `internal/bridgecommand/bridgecommand.go:242`; `extension/background.js:58`, `:2609`; `extension/manifest.json:15` |
| Bridge-token file paths | Token lookup walks the checkout / executable directory for `.bridge-token`; `HANDCIUM_BRIDGE_TOKEN` (legacy `DIA_BRIDGE_TOKEN`) wins. | `handcium/tabdriver/tabdriver.go:32`, `:106-133`, `:192-198` |

Browser capability receipts for the assumption being Chromium-only: the shipped extension is
MV3 with `debugger` and loopback host permission (`extension/manifest.json:7-18`), which is the
Chrome-family debugger attach route ([Chrome debugger API](https://developer.chrome.com/docs/extensions/reference/api/debugger),
as cited at `docs/research/browsers/01-engine-matrix.md:22`, `:85`).

---

## 2. How a site adapter binds to a browser tab

| Layer | Binding | Receipt |
|---|---|---|
| Site model | A `Site` is data: id, `Home`, conversation regex, composer / type / send / stop / clear / record JavaScript, timings. No browser API. | `handcium/sites/sites.go:15-32` |
| Four known sites | `chatgpt`, `claude`, `mistral`, `gemini` each supply their own `Home` and composer; ChatGPT/Claude/Mistral have REST record scripts, Gemini has none by design. | `handcium/sites/sites.go:126-131`; `handcium/sites/chatgpt.go:79-100`; `handcium/sites/claude.go:109-128`; `handcium/sites/mistral.go:98-116`; `handcium/sites/gemini.go:33-53` |
| Site selection | `Get()` takes the argument, then `HANDCIUM_SITE` (legacy `DIA_SITE`), then `chatgpt`; `agent.SessionSite` repeats that order for sessions. | `handcium/sites/sites.go:135-145`; `handcium/agent/state.go:456-475` |
| Tab driver interface | `turn.Driver` = `EnsureWindow`, `Claim`, `ActivateTab`, `Attach`, `CloseTab`, `TidyWindows`; `turn.Tab` = `ID`, `Eval`, `CDP`, `Reload`, `Close`. | `handcium/turn/turn.go:136-152` |
| Concrete binding | `driverWrap.Claim/Attach/ActivateTab/CloseTab` call owner-scoped bridge commands and verify the worker's `ownerVerified` / `tabId` receipt; `tabWrap` adapts the returned tab. | `cmd/handcium/wire.go:101-102`, `:154-205` |
| Session → owner | `driverFor()` derives the owner from the session's `tabNonce` (`acp-<hex>`), so a tab is bound to a session, not to a browser instance. | `handcium/agent/agent.go:213-226` |
| Extension-side binding | `attach(tabId, requiredOwner)` checks ownership, attaches `chrome.debugger` 1.3, enables `Runtime`/`Network`/`Page`, and refuses a tab owned by another session. | `extension/background.js:194-260` |
| Model menu reads | Per-site read scripts (`Read`, `ClaudeRead`, `GeminiRead`, `MistralRead`) and the shared menu script are page JS expressions evaluated on the claimed tab. | `handcium/models/switch.go:11-...`, `:115-118` (read/menu maps); `handcium/models/refresh.go:160` |
| Model switching | `Switch()` opens the picker and picks an option with `Input.dispatchMouseEvent` and `Input.dispatchKeyEvent` through `Tab.CDP`. | `handcium/models/switch.go:129`, `:220`, `:231`, `:239` |
| Turn typing / reload | `typeByCDP()` focuses the composer with `Eval`, then types with `Input.insertText` and falls back to `Input.dispatchKeyEvent`; frozen-tab recovery uses `Page.reload`. | `handcium/turn/turn.go:632-634`, `:661`, `:925` |
| Record read | Record scripts are same-origin page `fetch()` calls (ChatGPT `/api/auth/session` token, then `/backend-api/conversation/…`; Claude `/api/organizations` then the conversation URL), executed through `Tab.Eval`. | `handcium/sites/chatgpt.go:36`, `:44`; `handcium/sites/claude.go:42`, `:51`; `handcium/turn/turn.go:460` |
| Allowed CDP set | The Go side and the extension agree on exactly four scoped methods: `Input.insertText`, `Input.dispatchKeyEvent`, `Input.dispatchMouseEvent`, `Page.reload`. | `handcium/tabdriver/tabdriver.go:281-294`; `extension/background.js:2442`, `:2476-2478` |

So: the site descriptors themselves are browser-neutral, but the *actuation* path — menu
switching, composer typing, record reads and reload — assumes a debugger-grade channel is
available on the tab. The agent never declares that assumption; it is implicit in
`Tab.CDP` and in the four-method allowlist.

---

## 3. What breaks in Firefox or Safari, and which calls have no fallback

### 3.1 No `chrome.debugger`

Firefox has no `chrome.debugger` namespace at all, and CDP is removed in Firefox 141
([MDN manifest_version](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/manifest.json/manifest_version),
[CDP retirement](https://fxdx.dev/cdp-retirement-in-firefox/), cited at
`docs/research/browsers/01-engine-matrix.md:38`). Safari has no debugger namespace either
([Apple: Safari web extensions](https://developer.apple.com/documentation/safariservices/safari-web-extensions),
cited at `docs/research/browsers/01-engine-matrix.md:46`).

Calls with **no fallback** in the agent path:

| Broken call | Where | Why there is no fallback |
|---|---|---|
| `chrome.debugger.attach({tabId}, '1.3')` and the `Runtime.enable` / `Network.enable` / `Page.enable` setup | `extension/background.js:224`, `:256-260` | If the namespace is absent, `attach()` throws before any tab is usable; every `Claim`/`Attach` in `cmd/handcium/wire.go:154-199` fails. The only attach error handling is for "Another debugger is already attached" and "different extension"/"target_closed" (`extension/background.js:233-243`), not for a missing API. |
| `Tab.CDP("Input.insertText" / "Input.dispatchKeyEvent")` for typing | `handcium/turn/turn.go:634`, `:661`; allowlist `handcium/tabdriver/tabdriver.go:281-294` | No DOM-based typing path is wired into `turn.Conversation`; the `Site.Type` script is only used when CDP typing fails *inside a Chromium tab* (`handcium/turn/turn.go:555-569`). |
| `Tab.CDP("Input.dispatchMouseEvent" / "Input.dispatchKeyEvent")` for model-menu switching | `handcium/models/switch.go:220`, `:231` | `models.Switch` has no other way to choose a menu option; the read scripts only observe the picker. |
| `Tab.CDP("Page.reload")` for frozen-tab recovery | `handcium/turn/turn.go:925` | The tab-level `Reload` command is the preferred route (`handcium/turn/turn.go:131-134`, `cmd/handcium/wire.go:101-102`), but the CDP call remains in the flow. |
| `chrome.debugger.sendCommand` direct dispatch in the command handler | `extension/background.js:187`, `:256`, `:771` | `scopedCommand` refuses every CDP method outside the four-method set (`extension/background.js:2476-2478`), so a replacement cannot be smuggled in as another `cdp` call. |

Existing debugger-free paths (real, but not a drop-in for the four above): `tab_go` navigate /
reload / back (`extension/background.js:1236-1240`), `dom_read` (`extension/background.js:1884-1890`),
`dom_search` + send (`extension/background.js:1965-1972`), `dom_click` / `dom_fill` / `dom_key`
(`extension/background.js:2073-2079`), and a synthetic-click fallback for zero-size boxes
(`extension/background.js:643-645`). They are all built on `chrome.scripting`, whose host
access is bounded by the manifest (`extension/background.js:1884-1890` comment;
`extension/manifest.json:14-18`), and the research puts Firefox/Safari in a
content-script-limited tier that needs a second action model
(`docs/research/browsers/01-engine-matrix.md:208`).

### 3.2 Different native-messaging keys

This repository does **not** use native messaging. The extension polls a loopback HTTP bridge
from its service worker (`extension/background.js:58`, `:2609`) using `fetch`, with HMAC
request signing (`extension/bridge-auth.js:1-8`) and a host permission for
`http://127.0.0.1:9777/*` (`extension/manifest.json:15`). That choice is portable across
Chromium forks but not across engines: Chromium host manifests allow-list by `allowed_origins`,
Firefox by `allowed_extensions`, and Safari has no host-manifest file at all — its containing
app receives messages through `SafariWebExtensionHandler`
([Chrome native messaging](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging),
[MDN](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging),
[Apple sample](https://developer.apple.com/documentation/safariservices/messaging-a-web-extension-s-native-app),
cited at `docs/research/extension/02-cross-browser-apis.md:117-121`; path table at
`docs/research/browsers/01-engine-matrix.md:157-164`). No path in the Go agent calls
`connectNative`/`sendNativeMessage`, so adding a host manifest would require a new transport
seam, not a config change.

### 3.3 No bridge fetch from page context

The command channel is a long-poll `GET /cmd?ack=1&scoped=1` from the worker, with a 40-second
abort (`extension/background.js:2596-2612`) and a bridge-side 25-second queue wait
(`internal/bridge/bridge.go:53`). Loopback fetch from an extension worker is a Chromium-host-
permission behavior; the existing audit flags it as medium risk on Firefox and high on Safari
(`docs/research/audit/05-current-extension.md:367`, `:379`), and the engine matrix states a
content-script-limited browser may not be able to reach a local process this way at all
(`docs/research/browsers/01-engine-matrix.md:221`).

Consequences in the agent path:

- `tabdriver.Post` never gets a scoped worker receipt and raises `BridgeUnavailable`
  (`handcium/tabdriver/tabdriver.go:203-225`, `:325-348`).
- `tabdriver.Call` first requires `scopedBrowserCommands == true` and the exact scoped protocol
  (`handcium/tabdriver/tabdriver.go:379-380`) — with no poller there is no receipt, so scoped
  commands are refused before reaching any browser.
- `HealthState` reports `asleep` with "nothing is polling the bridge (Dia's background worker
  may be asleep)" and "Dia's background worker is asleep … bring Dia to the front"
  (`handcium/tabdriver/tabdriver.go:472`, `:481`, `:512`); the agent turns that into "Open Dia
  on a chatgpt.com tab…" (`handcium/agent/prompt.go:401`).
- The only wake mechanism is a macOS `open -a Dia`, which is a no-op when the app path is
  missing (`internal/mcpserver/server.go:410-415`).
- `ensureBridge()` starts a local bridge process but cannot start or wake a browser
  (`cmd/handcium/wire.go:278-299`).

Site record `fetch()` calls are different: they are same-origin page requests injected through
`Eval` (`handcium/sites/chatgpt.go:36`, `:44`; `handcium/sites/claude.go:42`, `:51`), so the
fetch itself would survive in any engine that can inject and evaluate the script — but on
Firefox/Safari there is currently no CDP `Runtime.evaluate` to do that injection, and the
`eval` command's receipt is worker-scoped (`handcium/tabdriver/tabdriver.go:295-300`).

---

## 4. What already is browser-agnostic

| Area | Why no change is needed | Receipt |
|---|---|---|
| Site descriptors | Pure Go data plus page-JS strings; no extension or browser API. Markup drift is a per-site concern, not a per-browser one. | `handcium/sites/sites.go:1-7`, `:15-32` |
| Model read scripts | Page JS that reads the picker's DOM; engine-neutral if injected. | `handcium/models/switch.go:11-118`; `handcium/models/refresh.go:160` |
| Record semantics / turn algorithm / state | Go-only logic, reached through narrow `Tab` interfaces; the interfaces are the seams a per-browser driver would implement. | `handcium/turn/turn.go:131-152`; `handcium/agent/state.go:201-299` |
| Session-to-tab ownership model | Owner is derived from the session nonce and verified by the worker; the Go side has no browser-specific field. | `handcium/agent/agent.go:213-226`; `cmd/handcium/wire.go:154-205` |
| Bridge protocol and auth | HMAC-signed HTTP over loopback with fixed port, scoped protocol version, and no CORS headers. Any client that can speak HTTP to the address can use it. | `internal/bridge/bridge.go:2-17`, `:51-53`; `extension/bridge-auth.js:1-8` |
| Env naming layer | One package maps `HANDCIUM_*` → `DIA_*` legacy; renaming a config key is a one-line change here. (The strings still say Dia, but the mechanism is engine-neutral.) | `internal/envcompat/envcompat.go:1-5`, `:23-34` |
| Extension auth primitive | Web Crypto `crypto.subtle` HMAC is standard in all three engines. | `extension/bridge-auth.js:1-8` |
| Extension install surface (mechanism) | Hand-loaded unpacked MV3 extension is documented and supported in Chromium; the same idea exists per engine, only the page and manifest shape differ. | [Chrome developer-mode load](https://developer.chrome.com/docs/extensions/get-started/tutorial/hello-world#load-unpacked), cited at `docs/research/extension/08-store-policy-debugger.md:132` |

Caveat: "browser-agnostic" here means the Go logic needs no engine-specific rewrite. The
injection channel that feeds `Eval` and the bridge fetch is still engine-specific.

---

## 5. Touch-point table: adapter feature → files → per-browser requirement

| Adapter feature | Files (receipts) | Assumption today | What a per-browser path must supply |
|---|---|---|---|
| Browser launch / wake | `internal/mcpserver/server.go:406-418`; `extension/manifest.json:5` | `/Applications/Dia.app`, `open -a Dia`, Dia named in copy | A per-engine launch/wake implementation (or "already open" contract), plus neutral operator copy; no path/profile is configurable today. |
| Config / env | `internal/envcompat/envcompat.go:3-5`, `:23-34`; `handcium/agent/agent.go:9`; `handcium/agent/state.go:456-458` | `DIA_*` legacy names still read | Keep the aliases or add per-browser defaults; no engine value is stored anywhere. |
| Bridge address / token | `internal/bridge/bridge.go:51-53`, `:1381`; `extension/background.js:58`; `extension/manifest.json:15`; `handcium/tabdriver/tabdriver.go:32`, `:170-179` | One fixed loopback port and one token file | Either the same loopback fetch on each engine or a native-messaging host; on Firefox the allow-list key is `allowed_extensions`, on Safari there is no host manifest (`docs/research/extension/02-cross-browser-apis.md:117-121`). |
| Tab claim / ownership | `cmd/handcium/wire.go:154-205`; `handcium/agent/agent.go:213-226`; `extension/background.js:194-260` | `chrome.tabs` + `chrome.debugger.attach` | An engine tab API with an equivalent ownership proof and an attach/session primitive; Firefox/Safari cannot use `chrome.debugger` (`docs/research/browsers/01-engine-matrix.md:38`, `:46`). |
| Page evaluation (`Eval`) | `handcium/turn/turn.go:405`, `:460`, `:555`, `:681`; `handcium/tabdriver/tabdriver.go:295-300` | Worker-scoped `eval` receipt backed by debugger/scripting | A script-injection route with a receipt the worker can sign; note site records use same-origin page fetch (`handcium/sites/chatgpt.go:36`, `:44`). |
| Typing / composer input | `handcium/turn/turn.go:632-634`, `:661`; `handcium/models/switch.go:220`, `:231` | Four-method CDP Input allowlist (`handcium/tabdriver/tabdriver.go:281-294`; `extension/background.js:2442`) | A DOM/synthetic-event action model for `Input.insertText`, `Input.dispatchKeyEvent`, `Input.dispatchMouseEvent` — none exists as a drop-in today. |
| Model menu read / switch | `handcium/models/switch.go:11-118`, `:129`, `:239`; `cmd/handcium/models.go:59`, `:64-67` | Reads are page JS; switching is CDP input; reads need a foreground tab ("Dia parks its start page in the background") | Keep the read scripts; supply a per-engine picker driver and a foreground/navigation contract. |
| Reload / frozen-tab recovery | `handcium/turn/turn.go:925`, `:131-134`; `extension/background.js:1236-1240` | CDP `Page.reload` plus a tab-level `tab_go` fallback | Route reload through the per-engine navigation command; avoid CDP entirely. |
| Debugger-free DOM actions | `extension/background.js:643-645`, `:1884-1890`, `:1965-1972`, `:2073-2079` | `chrome.scripting` with manifest host permissions | Map to `browser.scripting` on Firefox and Safari content-script injection; re-check host permissions and send-confirm guards. |
| Health / asleep diagnosis | `handcium/tabdriver/tabdriver.go:379-380`, `:472`, `:481`, `:512`; `cmd/handcium/wire.go:29-45` | A poller must answer with the scoped protocol; text names Dia | A per-engine health source and neutral "the browser stopped answering" copy. |
| Setup / operator copy | `internal/setuptools/register.go:1178`, `:1184`; `handcium/agent/prompt.go:53`, `:401`; `internal/bridge/bridge.go:1381` | "Dia must be open", `chrome://extensions`, "Open Dia on a chatgpt.com tab" | Per-browser load instructions and neutral recovery text. |
| MCP surface | `internal/mcpserver/tools2.go:33-53`, `:104`, `:120-150`; `internal/mcpserver/server.go:406-418` | Unavailable tools are described as "Not available on Dia"; allowed CDP methods mirror `cdp-guard.js` | Per-engine capability listing; Firefox/Safari will have more unavailable tools than Dia. |

### Gaps / not run

- No browser was launched, no extension loaded, and no live `chrome.debugger` attach was
  attempted; this is a source audit only. The Firefox/Safari capability facts come from the
  repository's cited research (`docs/research/browsers/01-engine-matrix.md:38`, `:46`, `:157-164`,
  `:208`, `:221`; `docs/research/extension/02-cross-browser-apis.md:117-121`) and their primary
  URLs, not from a fresh browser run this session.
- `extension/background.js` was read in targeted slices (grep plus the attach, scoped-command,
  fallback and poll sections), not end to end again; the prior full read is recorded at
  `docs/research/audit/05-current-extension.md:10-27`.
- Exact line numbers for the long read/menu script bodies in `handcium/models/switch.go` are
  given as a range (`:11-118`) because the constants span that block; the switching calls are
  exact at `:220` and `:231`.
- No implementation decision is made here; this report only names the touch points.
