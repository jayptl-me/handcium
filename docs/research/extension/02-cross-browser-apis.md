# 02 — Cross-browser extension APIs (Chromium / Gecko / WebKit)

Research for Handcium's B2 brief. Mode: research only. Every claim carries a URL or repo file:line;
anything without one is marked UNVERIFIED.

Primary sources used (fetched and read 18 Dec 2026):

- BCD — [mdn/browser-compat-data](https://github.com/mdn/browser-compat-data) `webextensions/api/*.json` and `webextensions/manifest/*.json` (per-API support tables with since-versions; cited below as "BCD").
- Chrome native messaging: [developer.chrome.com/docs/extensions/develop/concepts/native-messaging](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging) (current) and [developer.chrome.com/docs/apps/nativeMessaging](https://developer.chrome.com/docs/apps/nativeMessaging) (legacy apps doc).
- Firefox native messaging/manifests: [MDN Native messaging](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging), [MDN Native manifests](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_manifests).
- Firefox MV3: [extensionworkshop Manifest V3 migration guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/).
- Chrome MV2 timeline: [developer.chrome.com/docs/extensions/develop/migrate/mv2-deprecation-timeline](https://developer.chrome.com/docs/extensions/develop/migrate/mv2-deprecation-timeline).
- Safari: [Apple — Packaging a web extension for Safari](https://developer.apple.com/documentation/safariservices/packaging-a-web-extension-for-safari), [Apple — Running your Safari web extension](https://developer.apple.com/documentation/safariservices/running-your-safari-web-extension), [Apple — Messaging a Web Extension's native app](https://developer.apple.com/documentation/safariservices/messaging-a-web-extension-s-native-app).
- Chromium ID algorithm read from source: `components/crx_file/id_util.cc` ([source view](https://source.chromium.org/chromium/chromium/src/+/main:components/crx_file/id_util.cc)).
- Real manifests read from the shipped products' repos (paths quoted in §6).

---

## 1. Packaging deltas

### MV2 vs MV3 per engine

| Engine | MV2 | MV3 | Notes |
|---|---|---|---|
| Chromium (Chrome) | Disabled for all users with Chrome 138 (24 Jul 2025); policy `ExtensionManifestV2Availability` removed with Chrome 139 (Aug 2025); remaining MV2 extensions removed from the Chrome Web Store 31 Aug 2026 | Required since Chrome 88 | [Chrome MV2 deprecation timeline](https://developer.chrome.com/docs/extensions/develop/migrate/mv2-deprecation-timeline) |
| Gecko (Firefox) | Fully supported, no sunset announced | Supported since Firefox 109 (BCD `manifest/action` firefox=109); MV3 is additive, not a replacement | [extensionworkshop MV3 guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/); BCD |
| WebKit (Safari) | Supported from Safari 14 | Supported from Safari 15.4 (BCD `manifest.background.service_worker` safari=15.4; `manifest.action` safari=15.4) | Safari never forced MV3; `background.persistent` on Safari 14.1+ is "Manifest V2 only" (BCD `manifest/background.json`) |

### Background: `background.scripts` vs `background.service_worker`

- `background.service_worker`: Chrome 88+, Safari 15.4+, **Firefox never** (BCD `manifest/background.json`: firefox=false). Firefox MV3 uses `background.scripts` (non-persistent event pages); event pages exist from Firefox 106, and "in Firefox 105 and earlier, event pages are run as if they are a persistent background page" ([extensionworkshop MV3 guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/)).
- Cross-browser manifests commonly carry both keys. From Firefox 121 the presence of `service_worker` no longer blocks the Firefox background page from starting (same guide). Bitwarden does exactly this: `background.service_worker` plus a `__firefox__background.scripts` override — [bitwarden/clients `apps/browser/src/manifest.v3.json`](https://github.com/bitwarden/clients/blob/main/apps/browser/src/manifest.v3.json) (lines 30–37 in the file as read 18 Dec 2026).
- `background.persistent`: meaningful only in MV2. Chrome MV2 uses `background.persistent: true` + `background.page`; Firefox ignores it in MV3 (MV3 is non-persistent) and Safari allows it "for use in Manifest V2 only" (BCD `manifest/background.json` persistent note). Dark Reader's MV2 manifest is the canonical persistent-page example: [`darkreader/darkreader src/manifest.json`](https://github.com/darkreader/darkreader/blob/master/src/manifest.json) (`"background": {"persistent": true, "page": "background/index.html"}`).
- `background.type: "module"`: Chrome 92+, Firefox 112+, Safari 16.4+ (BCD `manifest/background.json`). uBOL uses it in both engines: [`uBOL-home chromium/manifest.json`](https://github.com/uBlockOrigin/uBOL-home/blob/main/chromium/manifest.json) and [`firefox/manifest.json`](https://github.com/uBlockOrigin/uBOL-home/blob/main/firefox/manifest.json).

### `browser_specific_settings` vs `applications`

- `browser_specific_settings`: Firefox 42+, Safari 14+ (BCD `webextensions/manifest/browser_specific_settings.json`); Chromium rejects it. Gecko sub-key `gecko` carries `id` and `strict_min_version`; `gecko_android` exists since Firefox 113 (BCD; used by uBOL's Firefox manifest).
- `applications` is the older key name, kept working in Gecko for compatibility and deprecated in favor of `browser_specific_settings`. It has no BCD entry anymore (fetch of `webextensions/manifest/applications.json` returns 404). UNVERIFIED: exact Gecko version where the alias stopped being recommended (MDN's `browser_specific_settings` page describes the rename but I did not verify a cutoff version).

### `host_permissions`

- As a manifest key: Chrome 88+ (introduced with MV3), Firefox 109+ (MV3), Safari 15.4+ (BCD `webextensions/manifest/host_permissions.json`).
- In Firefox MV2, host permissions are declared inside `permissions`/`optional_permissions` instead ([extensionworkshop MV3 guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/): "In Manifest V2, an extension requests its host permissions in the manifest.json permissions or optional_permissions keys").
- Firefox MV3 quirk: from Firefox 127, `host_permissions` are shown in the install prompt and granted at install; in Firefox 126 and earlier they were neither shown nor granted at install ([extensionworkshop MV3 guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/)).
- Chromium MV3: host permissions move out of `permissions`; broad `<all_urls>`-class host permissions are granted opt-in by the user (the install-time "allow on every site" is an interactive choice), and `optional_host_permissions` exists. Bitwarden's MV3 manifest declares `"host_permissions": ["https://*/*", "http://*/*"]` ([bitwarden manifest.v3.json](https://github.com/bitwarden/clients/blob/main/apps/browser/src/manifest.v3.json)); uBOL instead requests only `activeTab` + `declarativeNetRequest` and keeps `<all_urls>` optional ([uBOL chromium/manifest.json](https://github.com/uBlockOrigin/uBOL-home/blob/main/chromium/manifest.json)).

### `action` vs `browser_action`

- `action` (MV3): Chrome 88, Firefox 109, Safari 15.4 (BCD `webextensions/api/action.json`).
- `browser_action` (MV2): Chrome ≤87 (removed from Chrome when MV3 shipped — Chrome 88), Firefox 45+ (still supported in MV2; Firefox continues to allow MV2 extensions), Safari 14 (BCD `webextensions/api/browserAction.json`).
- Real-world split: Dark Reader still ships `browser_action` + `browser_action`-keyed MV2 ([darkreader src/manifest.json](https://github.com/darkreader/darkreader/blob/master/src/manifest.json)); Bitwarden carries `browser_action` in its MV2 base manifest and `action` in its MV3 manifest with `__firefox__`/`__safari__`/`__chrome__` sub-variants ([bitwarden clients src/manifest.json](https://github.com/bitwarden/clients/blob/main/apps/browser/src/manifest.json)).
- Firefox side-panel equivalent: `sidebar_action` (Firefox 54+, BCD `webextensions/api/sidebarAction.json`); Chrome has no `sidebar_action` and instead got `sidePanel` in 114. Bitwarden ships `__firefox__sidebar_action` and `__opera__sidebar_action` next to `__chrome__side_panel` ([bitwarden manifest.v3.json](https://github.com/bitwarden/clients/blob/main/apps/browser/src/manifest.v3.json)).

---

## 2. API availability matrix

Legend: works (version) / partial / missing. "since" numbers are from BCD (`webextensions/api/*.json`, fetched 18 Dec 2026); each row links the BCD source page. "Replacement" names the workaround for the missing cell.

| API | Chromium | Gecko | WebKit/Safari | Replacement for missing cells |
|---|---|---|---|---|
| `debugger` (attach, send CDP commands) | works (very old; `chrome.debugger`, Chromium-only API) | **missing — no extension API**; Firefox's DevTools remote-debugging protocol and geckodriver exist outside the extension sandbox ([Firefox remote debugging docs](https://firefox-source-docs.mozilla.org/devtools-backend/)) | **missing — none** ([Apple Safari Web Extensions docs](https://developer.apple.com/documentation/safariservices/safari-web-extensions) list no debugger API) | Page-driving on Gecko/Safari falls back to content scripts + `scripting`/`tabs.executeScript`; cross-engine automation uses WebDriver (chromedriver / geckodriver / safaridriver). UNVERIFIED: whether any Gecko fork exposes a CDP shim to extensions. |
| `tabs` | works (Chrome 4) | works (Firefox 45) | works (Safari 14) — [BCD tabs](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/tabs) | — |
| `scripting.executeScript` (MV3) | works (88) | works (102) | works (15.4) — [BCD scripting](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/scripting) | — |
| `tabs.executeScript` (MV2) | MV2 only (Chrome 5; removed with MV2 support) | works (45; still supported, no `version_removed` in BCD) | works (14; MV2 era) — [BCD tabs.executeScript](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/tabs/executeScript) | Chromium MV3 must use `scripting`. |
| `webRequest` (blocking listeners) | MV2 only. In MV3, blocking `webRequest` requires the `webRequestBlocking` permission and is restricted to policy-installed (enterprise) extensions — [Chrome webRequest docs](https://developer.chrome.com/docs/extensions/reference/api/webRequest). `webRequestAuthProvider` remains for auth in MV3 (used by Bitwarden and KeePassXC MV3 manifests) | works, blocking included, MV2 and MV3 ([extensionworkshop MV3 guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/); BCD webRequest firefox=45) | partial: full since Safari 18; Safari 14–17 supported it "Only ... with Manifest V2 extensions using persistent background content" (BCD `webextensions/api/webRequest.json`) | Chromium MV3 blocking → `declarativeNetRequest`. |
| `declarativeNetRequest` | works (84; `onRuleMatchedDebug` 84, debug-build/dev-channel only) | works (113; no `onRuleMatchedDebug` — BCD false) | works (15; `updateDynamicRules`/`updateSessionRules` 15.4) — [BCD declarativeNetRequest](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/declarativeNetRequest) | Gecko pre-113 / WebKit pre-15: blocking `webRequest`. |
| `cookies` | works (6) | works (45) | works (14) — [BCD cookies](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/cookies) | — |
| `proxy` | exists but different shape: Chrome's `proxy.settings` config API is not the WebExtension `proxy` API (BCD note: "The `proxy` namespace exists, but the behavior does not match the MDN documentation" → [Chrome proxy docs](https://developer.chrome.com/docs/extensions/reference/api/proxy)) | works (55; `proxy.settings`/`onRequest` 60) | **missing** — no extension proxy API | Safari: none in the extension; users configure system proxies. UNVERIFIED: whether any Safari 17+ private API covers it (nothing in Apple's Web Extensions docs). |
| `downloads` | works (22) | works (47) | **missing** — [BCD downloads](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/downloads) (safari=false) | None as an API. Workaround: `<a download>` click in the page or `tabs.create` — not equivalent (no progress/pause). |
| `alarms` | works (22) | works (45) | works (14) — [BCD alarms](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/alarms) | — |
| `storage.session` | works (102; 1 MB quota before 112) | works (115) | works (16.4) — [BCD storage.session](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/storage/session) | Older engines: `storage.local` + clearing on browser start yourself. |
| `sidePanel` | works (114) | **missing** — use `sidebar_action` (54) | **missing** — none | Firefox: `sidebar_action`; Safari: none (no side-panel API in Apple's docs). |
| `offscreen` | works (109; Chromium-only, absent from Gecko/WebKit extension APIs) | **missing** — none; event pages make most offscreen use cases unnecessary | **missing** — none | Gecko/WebKit: run work in the background page/event page; Safari: containing app can do native work via native messaging. |
| `nativeMessaging` | works (`runtime.connectNative` 29) | works (50) | works (14, but routed through the containing app — [Apple native app messaging sample](https://developer.apple.com/documentation/safariservices/messaging-a-web-extension-s-native-app)) | — |
| `runtime.getBrowserInfo` | **missing** | works (51) — [BCD runtime.getBrowserInfo](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/runtime/getBrowserInfo) | **missing** | Chromium: `navigator.userAgentData` brands / UA string; Safari: UA + capability probes (§5). |
| `runtime.getPlatformInfo` | works (29) | works (45) | works (14) — [BCD runtime.getPlatformInfo](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/runtime/getPlatformInfo) | — |
| `identity` | works (29; `getAuthToken` is Google-account specific) | partial (53: `getRedirectURL`, `launchWebAuthFlow`; no `getAuthToken`) | **missing** (BCD identity safari=false) — [BCD identity](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/identity) | Safari: OAuth in the containing app or a plain redirect flow with `identity.getRedirectURL` unavailable — build the redirect endpoint yourself. |
| `userScripts` (bonus, relevant to page-driving) | works (120) | works (136) | **missing** — WebKit bug [271472](https://webkit.org/b/271472) (BCD `webextensions/api/userScripts.json`) | Gecko pre-136: `user_scripts` legacy API, granted only to user-script managers on AMO ([extensionworkshop MV3 guide](https://extensionworkshop.com/documentation/develop/manifest-v3-migration-guide/)). |

---

## 3. Native messaging exactly

### Framing (same on Chromium and Gecko)

Each message: a **32-bit unsigned length in native byte order** (little-endian on x86/ARM Apple and Windows), then **UTF-8 JSON** of exactly that many bytes; same format both directions over stdin/stdout ([MDN Native messaging](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging): "preceded with an unsigned 32-bit value containing the message length in native byte order"; [Chrome native messaging](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging): "serialized using JSON, UTF-8 encoded and is preceded with 32-bit message length in native byte order"). The first argv to the host process is the caller's origin (e.g. `chrome-extension://<id>/`) ([Chrome doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging)).

### Size limits

| Direction | Chromium | Gecko | WebKit |
|---|---|---|---|
| host → browser | **1 MB** (1,048,576 bytes) — [Chrome doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging) | **1 MB** — [MDN](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging) | UNVERIFIED — Apple documents no byte limit for the containing-app message path ([Apple messaging doc](https://developer.apple.com/documentation/safariservices/messaging-a-web-extension-s-native-app)) |
| browser → host | **64 MiB** per the current extensions doc; the legacy apps doc still says **4 GB** ([current](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging) vs [legacy](https://developer.chrome.com/docs/apps/nativeMessaging)) — plan for 64 MiB, it is the tighter published number | **4 GB** — [MDN](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging) | UNVERIFIED (same doc gap) |

### stderr

- Chromium: stderr output from the host is not part of the protocol; it lands in Chrome's error log, visible only with `--enable-logging`. Legacy doc wording: "When the native messaging host fails to start, writes to stderr or when it violates the communication protocol, output is written to the error log of Chrome" ([legacy apps doc](https://developer.chrome.com/docs/apps/nativeMessaging)); the current doc shows the same via its "Debug native messaging" section ([current doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging)). Writing to **stdout** by mistake corrupts the framing and surfaces as a protocol violation.
- Gecko: stderr is redirected to the **browser console** — "If the native application sends any output to stderr, the browser will redirect it to the browser console" ([MDN](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging)). Much easier debugging surface.

### Host-manifest JSON schema

Shared keys (MDN [Native manifests](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_manifests) and Chrome doc):

```json
{
  "name": "com.my_company.my_application",
  "description": "My Application",
  "path": "/absolute/path/to/host",
  "type": "stdio",
  "allowed_extensions": ["id@example.org"],
  "allowed_origins": ["chrome-extension://knldjmfmopnpolahpmmgbagdohdnhkik/"]
}
```

- `name`: Gecko regex `^\w+(\.\w+)*$` (upper or lower case) (MDN); Chromium requires **lowercase** alphanumeric, underscores and dots ([Chrome doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging)).
- `path`: **absolute on macOS/Linux, may be relative to the manifest on Windows** (MDN: "On Windows, this may be relative to the manifest itself. On macOS and Linux, it must be absolute."). Chromium's doc examples use absolute Windows paths; UNVERIFIED whether Chromium also allows relative paths on macOS/Linux as Gecko does.
- `type`: `"stdio"` only.
- Allow-list key: **`allowed_extensions`** (Gecko — array of add-on IDs) vs **`allowed_origins`** (Chromium — array of full `chrome-extension://<id>/` origins, no wildcards) ([Chrome doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging); MDN).
- Safari: **no host-manifest file at all.** The containing app IS the host; the extension's `runtime.connectNative`/`sendNativeMessage` calls are delivered to the app's `SafariWebExtensionHandler` as an `SFExtensionMessageKey`-keyed userInfo dict ([Apple sample](https://developer.apple.com/documentation/safariservices/messaging-a-web-extension-s-native-app)). Whether the `name` string is forwarded to the app is not documented by Apple; community write-ups report it is effectively ignored ([mv3-extension.com native messaging write-up](https://mv3-extension.com/core-apis-cross-browser-data-management/native-messaging-host-integration/native-messaging-in-firefox-and-safari/)) — UNVERIFIED against Apple docs.

### Real file paths per OS per browser

Chromium ([Chrome native messaging doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging); Chrome 146 split Chrome-for-Testing onto its own paths):

| | macOS system | macOS user | Linux system | Linux user | Windows |
|---|---|---|---|---|---|
| Google Chrome | `/Library/Google/Chrome/NativeMessagingHosts/` | `~/Library/Application Support/Google/Chrome/NativeMessagingHosts/` | `/etc/opt/chrome/native-messaging-hosts/` | `~/.config/google-chrome/NativeMessagingHosts/` | registry (below) |
| Chromium | `/Library/Application Support/Chromium/NativeMessagingHosts/` | `~/Library/Application Support/Chromium/NativeMessagingHosts/` | `/etc/chromium/native-messaging-hosts/` | `~/.config/chromium/NativeMessagingHosts/` | registry (below) |

- Windows (Chromium): key `HKEY_LOCAL_MACHINE\SOFTWARE\Google\Chrome\NativeMessagingHosts\<name>` or `HKEY_CURRENT_USER\SOFTWARE\Google\Chrome\NativeMessagingHosts\<name>`, default value = full path to the manifest JSON; Chrome queries the 32-bit registry view first, then 64-bit ([Chrome doc](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging)).
- Edge/Brave/Vivaldi follow the same scheme under their own registry paths and profile dirs (e.g. `...\Microsoft\Edge\NativeMessagingHosts\...`). UNVERIFIED this session — confirm each vendor's doc before shipping (the 1Password Flatpak bridge article shows the per-brand path drift in practice: [daal.cloud article](https://daal.cloud/articles/flatpak-1password-browser-bridge/)).

Gecko ([MDN Native manifests](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_manifests)):

| macOS system | macOS user | Linux system | Linux user | Windows |
|---|---|---|---|---|
| `/Library/Application Support/Mozilla/NativeMessagingHosts/<name>.json` | `~/Library/Application Support/Mozilla/NativeMessagingHosts/<name>.json` | `/usr/{lib,lib64}/mozilla/native-messaging-hosts/<name>.json` | `~/.mozilla/native-messaging-hosts/<name>.json` | `HKEY_CURRENT_USER\SOFTWARE\Mozilla\NativeMessagingHosts\<name>` (or HKLM), default value = manifest path; since Firefox 64 the `Wow6432Node` 32-bit view is checked first |

WebKit: no `NativeMessagingHosts` directory and no lookup — see above; the containing app receives the messages.

### How the extension id is formed per engine

- **Chromium**: SHA-256 of the extension's public key, **first 16 bytes hex-encoded, each hex digit mapped to a–p** (`0→a … f→p`), giving 32 chars. Read from source: `components/crx_file/id_util.cc` — `constexpr size_t kIdSize = 16; GenerateIdFromHash(...) { result = HexEncode(hash.first(kIdSize)); ConvertHexadecimalToIDAlphabet(&result); }` with `ch = 'a' + val` ([source](https://source.chromium.org/chromium/chromium/src/+/main:components/crx_file/id_util.cc)). Unpacked installs without a `key` field get a hash of the path instead (same file, `GenerateIdForPath`) — that is why unpacked extensions get a different, install-dependent id.
- **Gecko**: the developer chooses the id in `browser_specific_settings.gecko.id` — either an email-like string (`ping_pong@example.org`) or a GUID in braces (`{446900e4-71c2-419f-a6a7-df9c091e268b}`, Bitwarden's Firefox id). If omitted, Firefox generates one and AMO pins it ([MDN Native manifests](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_manifests); Bitwarden manifest).
- **Safari**: the extension is identified by the containing app's **bundle identifier**; the extension pages live under a per-install origin of the form `safari-web-extension://<UUID>`. The bundle-id claim is standard App Extension mechanics ([Apple — packaging doc](https://developer.apple.com/documentation/safariservices/packaging-a-web-extension-for-safari)); the `safari-web-extension://<UUID>` origin format is community-documented ([langfour PR #40](https://github.com/victorfriedrich/langfour/pull/40), [tern PR #35](https://github.com/TorstenDittmann/tern/pull/35)) — treat "UUID differs per install" as UNVERIFIED until tested on-device.

---

## 4. Safari specifically

- **Converter/packager**: `xcrun safari-web-extension-converter /path/to/extension` (docs now call it the "Safari web extension packager"; it "used to be named" differently per Apple's page). It creates an Xcode project containing a macOS/iOS app that installs the extension. Documented options: `--project-location`, `--rebuild`, `--app-name`, `--bundle-identifier` ("reverse-DNS-style … unique to your app in your developer account"), `--swift` / `--objc`, `--ios-only` / `--macos-only`, `--copy-resources` (default keeps a live reference to the original files instead), `--no-open`, `--no-prompt`, `--force`, `--help`. It also prints every manifest key Safari doesn't support ([Apple — packaging doc](https://developer.apple.com/documentation/safariservices/packaging-a-web-extension-for-safari)).
- **Signing**: the containing app is a normal macOS/iOS app — it must be signed by your Apple Developer Program identity for distribution (App Store or Developer ID + notarization for outside the store). The Apple packager page directs distribution to the App Store ([Apple — packaging doc](https://developer.apple.com/documentation/safariservices/packaging-a-web-extension-for-safari)).
- **Unsigned during development**: two paths, both verified in [Apple — running your Safari web extension](https://developer.apple.com/documentation/safariservices/running-your-safari-web-extension):
  - Safari Settings → **Developer** tab → **Add Temporary Extension…** — "Safari removes temporary extensions after 24 hours or when you quit Safari."
  - **Develop → Allow Unsigned Extensions** (requires showing the Develop menu and an admin password prompt; Apple's own sample projects start with "Open Safari and choose Develop > Allow Unsigned Extensions" — [Apple native messaging sample](https://developer.apple.com/documentation/safariservices/messaging-a-web-extension-s-native-app)). Community documentation adds that this switch itself resets when Safari quits ([mv3-extension.com porting guide](https://mv3-extension.com/core-apis-cross-browser-data-management/cross-browser-api-compatibility/porting-a-chrome-extension-to-safari-with-xcode/)) — plausible and consistent with Apple's temporary-extension rule, but UNVERIFIED as an exact Safari-version-independent behavior.
- **`chrome.debugger` equivalent on Safari: none.** Apple's Web Extensions documentation has no debugger API, and the WebKit inspector protocol is not exposed to extensions. Community reporting on Safari automation says attaching to WebKit's WebContent debugging requires an Apple-held entitlement ([dev.to Safari automation write-up](https://dev.to/achiya-automation/7-things-i-learned-building-a-safari-browser-automation-tool-that-chrome-cant-do-2i6n)) — secondary source, UNVERIFIED against Apple docs.
- **What a page-driving product is left with on Safari**:
  - content scripts + `scripting.executeScript` (15.4+) and `tabs.executeScript` for MV2-era;
  - `declarativeNetRequest` for network shaping (15/15.4+);
  - native messaging into the containing app, where full native capability lives (AppleScript/`osascript`, `safaridriver` WebDriver, XPC services);
  - no CDP attach, no `userScripts` (WebKit bug [271472](https://webkit.org/b/271472)), no `downloads`, `proxy`, `identity`, `offscreen`, `debugger`, `sidePanel` (§2 matrix).
  The containing app + native messaging is the only escape hatch from those gaps, and App Store review rules govern what that app may do.

---

## 5. Detecting the host browser at runtime

Options compared:

| Signal | Where it works | Reliability | Spoofability / fork behavior |
|---|---|---|---|
| `browser.runtime.getBrowserInfo()` | Gecko only, Firefox 51+ ([BCD](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/runtime/getBrowserInfo)) | Highest for Gecko: returns `{name, vendor, version, build}` from the browser itself, not from any user-visible string | Gecko forks (LibreWolf, Waterfox, Tor) — UNVERIFIED what `name` they report; engine choice still correct since the API's existence *is* the Gecko signal |
| `navigator.userAgentData` (+ `.brands`) | Chromium only (Chrome 90+); **not implemented in Firefox or Safari** ([corbado.com UA-CH survey](https://www.corbado.com/blog/client-hints-user-agent-chrome-safari-firefox)) | Reliable Chromium marker; `.brands` even names the fork (Edge, Opera, Brave, Yandex) | Spoofable like any JS surface, but in practice forks set their own brand |
| Plain UA string | Everywhere, but reduced/frozen: Chromium sends a reduced UA + Client Hints; Safari freezes the OS version in its UA (and on iOS 26 reports a frozen iOS version); Firefox sends a traditional, unreduced UA but has floated freezing ([corbado.com](https://www.corbado.com/blog/client-hints-user-agent-chrome-safari-firefox), [openreplay.com](https://blog.openreplay.com/trust-user-agent/)) | Weakest: historical UA sniffing already breaks on forks (Comodo, Yandex, Samsung Internet masquerade) and users override it (about:config `general.useragent.override`, devtools overrides) | Fully spoofable by users and by privacy tools; the engine "Chrome", "Firefox", "Version/" tokens survive UA reduction, so engine *family* is still readable |
| Pure capability probing (e.g. does `browser.runtime.getBrowserInfo` exist? `navigator.userAgentData`? `browser.declarativeNetRequest.onRuleMatchedDebug`?) | Everywhere | Robust to cosmetic forks and to UA lies; matches what the code will actually call | Deliberately spoofable only by shims; honest probes tie detection to the exact features you need |

**Decision rule I would trust** (ordered, first match wins):

1. `typeof browser !== 'undefined' && typeof browser.runtime?.getBrowserInfo === 'function'` → Gecko; read name/version from it.
2. `typeof navigator.userAgentData !== 'undefined' && navigator.userAgentData.brands?.length` → Chromium family; read fork from `brands`.
3. Otherwise → WebKit/Safari.
4. Cross-check nothing against the UA string for engine choice; use it only for display. Gate every API call behind capability checks anyway (`browser.downloads?`), because forks can disable APIs and the matrix (§2) has partial cells in every engine.

This matches the standard webextensions guidance of feature-detecting rather than UA-sniffing, and keeps Handcium's adapter pick stable on Chromium forks and Gecko forks alike.

---

## 6. What shipped products do

Read from the actual manifests (all fetched 18 Dec 2026, URLs below):

| Product | Manifest(s) read | How it handles the three engines |
|---|---|---|
| **Bitwarden** | [apps/browser/src/manifest.v3.json](https://github.com/bitwarden/clients/blob/main/apps/browser/src/manifest.v3.json) + [src/manifest.json](https://github.com/bitwarden/clients/blob/main/apps/browser/src/manifest.json) (MV2 base) | One source manifest with `__chrome__` / `__firefox__` / `__safari__` / `__opera__` build-time key filtering. MV3 manifest: `background.service_worker` + `__firefox__background.scripts` (Firefox event page), `minimum_chrome_version: "134.0"`, `browser_specific_settings.gecko.id {446900e4-…}` with `strict_min_version: "141.0"`, `__chrome__side_panel` + `__firefox__sidebar_action` + `__opera__sidebar_action`, and per-engine `permissions` arrays (`__safari__permissions` includes `nativeMessaging`; `__firefox__` drops `offscreen`/`sidePanel`). The MV2 base manifest (persistent background page + `browser_action` + `webRequestBlocking`) carries the `__safari__permissions` set — i.e. Safari is served from the MV2 shape. |
| **1Password** | Closed source — the extension's manifest is not in any public repo. **UNVERIFIED: exact manifest shape per engine.** | What is verifiable: the desktop app registers a native messaging host (`com.1password.1password`) that the extension talks to for unlock/fill, with a localhost-WebSocket fallback channel ([daal.cloud Flatpak bridge article](https://daal.cloud/articles/flatpak-1password-browser-bridge/), [LinuxSBC gist](https://gist.github.com/LinuxSBC/7c39374130d2d443871ddde64cba18a3)) — secondary sources, not vendor docs. |
| **KeePassXC-Browser** | [keepassxc-browser/manifest.json](https://github.com/keepassxreboot/keepassxc-browser/blob/develop/keepassxc-browser/manifest.json) (source) and [dist/manifest_firefox.json](https://github.com/keepassxreboot/keepassxc-browser/blob/develop/dist/manifest_firefox.json) + [dist/manifest_chromium.json](https://github.com/keepassxreboot/keepassxc-browser/blob/develop/dist/manifest_chromium.json) (shipped) | Two shipped manifests: Chromium gets MV3 (`background.service_worker`, `minimum_chrome_version: "124"`, `webRequestAuthProvider`, `offscreen`); Firefox gets MV2 (`background.scripts` array, `webRequestBlocking` permission, host permissions inside `permissions`). No Safari product. The dist Firefox manifest ships without `browser_specific_settings` (id assigned at AMO submission). |
| **Dark Reader** | [src/manifest.json](https://github.com/darkreader/darkreader/blob/master/src/manifest.json) | One MV2 manifest for all engines: `browser_action`, `background.persistent: true` + `background.page`, permissions `<all_urls>` in `permissions` (MV2 style). Works on Firefox/WebKit engines that still accept MV2, and until Chrome 138 on Chromium. **UNVERIFIED: which manifest version the current Chrome Web Store listing ships** (the repo file is MV2; Chrome dropped MV2 in 2025, so the store build must differ — check the store listing before relying on this). |
| **uBlock Origin Lite** | [chromium/manifest.json](https://github.com/uBlockOrigin/uBOL-home/blob/main/chromium/manifest.json) + [firefox/manifest.json](https://github.com/uBlockOrigin/uBOL-home/blob/main/firefox/manifest.json) | MV3 on **both** engines, deliberately API-poor: only `activeTab`, `declarativeNetRequest`, `scripting`, `storage` — no `webRequest`, no native messaging. Chromium: `background.service_worker` (type module) + `host_permissions`. Firefox: same manifest keys but `background.scripts` (type module) instead of a service worker, `browser_specific_settings.gecko.id "uBOLite@raymondhill.net"` + `gecko_android` with `strict_min_version: "114.0"`, and `host_permissions` dropped from the Firefox manifest. Filtering runs through `declarative_net_request.rule_resources` on both engines — the clearest shipped proof that DNR is the one blocking primitive that spans Chromium ≥84 and Gecko ≥113. |

---

## Open items (UNVERIFIED, to close before design)

1. What Gecko forks report for `runtime.getBrowserInfo().name` (affects detection step 1's metadata, not engine choice).
2. Whether Chromium accepts a relative `path` in native-messaging host manifests on macOS/Linux (MDN documents it for Gecko; Chrome's doc examples are absolute).
3. Safari native-messaging byte limits and whether the `name` argument reaches the containing app (Apple docs are silent).
4. The exact Chrome Web Store manifest version of Dark Reader today (repo file is MV2).
5. `safari-web-extension://<UUID>` per-install UUID behavior (community-documented only).
6. Edge/Brave/Vivaldi native-messaging registry paths, per vendor docs.
