# Best-effort tier for structurally undrivable browsers (B11)

Date: 2026-12-18 (read 2026-12-18). Parent brief: `/Users/jay/Development/Projects/PersonalProjects/HandciumProject/handcium/plan/briefs/B11-best-effort-walls.md`.  
Scope: read-only research; no code changes. This builds on the judged matrix (`docs/research/browsers/01-engine-matrix.md`) and does **not** re-prove it. It documents the best a third-party agent can honestly do for WATCH ONLY / launched-session LIMITED rows, as tiers with no silent fakes.

## Evidence basis (primary sources used)

- Handcium matrix (baseline, already judged): `docs/research/browsers/01-engine-matrix.md` (rows/notes cited inline).
- Local macOS tool surface (this machine, command receipt): `safaridriver --help` and `man safaridriver` (both show `--mcp` / "Run as an MCP (Model Context Protocol) server using stdio transport"). Receipt: command output captured 2026-12-18 in session (see "safaridriver --mcp verification").
- WebKit WebDriver post (Safari driver model, launched session / remote automation): https://webkit.org/blog/6900/webdriver-support-in-safari-10/
- Firefox remote protocols (WebDriver BiDi/Marionette; CDP retirement context in matrix): https://firefox-source-docs.mozilla.org/remote/index.html
- Tor Browser plugins/add-ons policy (design wall): https://support.torproject.org/tor-browser/features/plugins/
- Apple Safari WebDriver user guide page (enablement context): https://support.apple.com/guide/safari/use-webdriver-ibrw8d34e799/mac (Apple Support; content is JS-rendered/minimal in fetch, see note) and WebKit blog above.
- Apple macOS accessibility permission (third-party control gate): https://support.apple.com/en-in/guide/mac-help/mh43185/mac ("Allow accessibility apps to access your Mac" — user must grant Accessibility permission in Privacy & Security; apps can control Mac only after grant).
- Apple Shortcuts user guide (URL scheme / automation scope): https://support.apple.com/en-in/guide/shortcuts/apd624386f42/ios and https://support.apple.com/en-in/guide/shortcuts/welcome/ios (Shortcuts runs shortcuts; URL scheme `shortcuts://run-shortcut...`; no claim of arbitrary third-party DOM control of other apps' webviews).
- Android UI Automator (OS-level UI read/act for own-test contexts; cross-app limits apply): https://developer.android.com/training/testing/other-components/ui-automator
- Android adb (debug bridge / shell / input capabilities; requires developer-enabled adb): https://developer.android.com/tools/adb
- Tauri WebDriver docs (launched-session driver; macOS gap / paid CrabNebula fork; embedded WebDriver server option): https://v2.tauri.app/develop/tests/webdriver/

**Honesty note:** "Best effort" here means OS/user-level assistance (accessibility/screenshot/scripting/adb). It is **not** the same as a web-driver/CDP attach to the user's real page state. Where a capability depends on app exposing AX, OS version, or user-granted permission, it is marked conditional. No silent fake: if page DOM/content cannot be reliably read/controlled, capability is NONE/LIMITED with wall stated.

## Capability legend (per row)

- **READ** = can obtain page/content text or UI structure (AX tree / UI dump / DOM via supported automation) without claiming CDP attach.
- **CLICK** = can trigger a click/tap on a known/control-locatable element (AX action / UIAutomator / AppleScript UI scripting).
- **TYPE** = can input text into a focused/locatable field.
- **NONE** = no supported third-party page-driving/read path beyond pixels alone (pixels may exist but are not structured read/click/type). Screenshot-only is noted separately as "pixel READ only (no structure)".

## 1) macOS best-effort (accessibility / screenshot / AppleScript UI scripting)

### Platform gates (apply to all macOS rows)
- **Accessibility (AX) control/read of other apps:** requires explicit user grant in Privacy & Security > Accessibility ("Allow accessibility apps to access your Mac"; user must turn permission on; caution to grant only trusted apps). Source: https://support.apple.com/en-in/guide/mac-help/mh43185/mac. Without this grant, AX read/click/type = NONE.
- **AppleScript UI scripting / System Events:** also depends on Automation/Accessibility permissions (macOS TCC model; permission prompt/gate). Source: Apple privacy/security model (same TCC family as above) — conditional; exact prompt name varies by macOS version (UNVERIFIED per-version string here).
- **screencapture (pixels):** can capture screen pixels (OS tool) but gives **no structured DOM**; therefore pixel READ only, no semantic CLICK/TYPE. (General macOS capability; not a page-driving API.)
- **AXManualAccessibility (Chromium/WebKit content exposure):** Chromium exposes an `AXManualAccessibility` attribute to force-enable accessibility tree for web content in some contexts (common in Chromium AX implementations). This is an implementation behavior, not a stable Apple third-party contract; exposure varies by browser/app and macOS version. Treat as **conditional/UNVERIFIED for third-party agent control of arbitrary browser** unless verified per app build. (Inference grounded in engine behavior; no Apple doc promising it.)
- **Safari AppleScript JS (`do JavaScript`)**: Safari allows JavaScript via Apple Events only when "Allow JavaScript from Apple Events" is enabled (Develop menu). Source: matrix cites Apple developer setting (https://developer.apple.com/documentation/safari-developer-tools/developer-settings) and WebKit blog context https://webkit.org/blog/6900/webdriver-support-in-safari-10/ (remote automation model). This is a Safari-specific path, not generic to all macOS browsers.

### macOS row-by-row (WATCH ONLY / relevant)

| Row (matrix) | Best capability (best-effort, macOS) | Switch / grant needed | Wall / reason | Sources |
|---|---|---|---|---|
| Tor Browser (Gecko ESR+Tor; WATCH ONLY) | READ: pixel-only screenshot possible. Structured AX read of page: **UNVERIFIED/likely constrained** (may expose some AX, but not a supported drive surface; Tor discourages add-ons). CLICK/TYPE via OS Accessibility/AppleScript UI scripting: **conditional** (only if Accessibility granted and controls exposed) — NOT reliable page-semantic control; NONE as supported page-driving. | User grants Accessibility (and Automation) permissions; user enables any needed AX; no supported Tor switch to make it automatable. | Tor design/policy wall: add-ons/plugins strongly discouraged; no supported page-driving API; fingerprinting/privacy model. OS-level scripting is outside Tor's support and brittle. | https://support.torproject.org/tor-browser/features/plugins/ ; matrix row Tor Browser (`docs/research/browsers/01-engine-matrix.md`) ; macOS AX gate https://support.apple.com/en-in/guide/mac-help/mh43185/mac |
| Midori (engine UNVERIFIED; WATCH ONLY) | READ: pixel-only screenshot. Structured READ/CLICK/TYPE via AX/UI scripting: **UNVERIFIED** (depends on actual engine/build; matrix engine unverified). | Accessibility/Automation grants if attempted. | Engine/API undocumented; no documented drive path. | matrix row Midori; macOS AX gate https://support.apple.com/en-in/guide/mac-help/mh43185/mac |
| Servo (WATCH ONLY) | READ: pixel-only. Structured READ/CLICK/TYPE: **NONE** (no supported page-driving API; experimental WebDriver in servoshell only when driver-launched). | N/A (no supported attach). | No consumer automation surface for user-open window. | matrix row Servo (https://servo.org/) |
| Ladybird (WATCH ONLY) | READ: pixel-only. Structured READ/CLICK/TYPE: **NONE** for user-open session (WebDriver/DevTools protocol only in launched session; alpha). | N/A for attach. | No third-party attach; early-stage. | matrix row Ladybird (https://ladybird.org/posts/alpha/) |
| NetSurf (WATCH ONLY) | READ: pixel-only. CLICK/TYPE: **NONE** (no JS/automation API; minimal engine). | N/A. | Own engine, no JS/extension/drive API. | matrix row NetSurf (https://www.netsurf-browser.org/about/) |
| Dillo (WATCH ONLY) | READ: pixel-only. CLICK/TYPE: **NONE** (no JS engine). | N/A. | No JS, no automation API. | matrix row Dillo (https://dillo-browser.github.io/) |
| Neutralino (WATCH ONLY; OS webview wrapper) | READ: pixel-only. Structured READ/CLICK/TYPE via AX/UI scripting: **conditional/UNVERIFIED** (depends on underlying OS webview exposing AX). No supported Neutralino drive API. | Accessibility/Automation grants. | No documented automation surface; webview-dependent. | matrix row Neutralino (https://neutralino.js.org/docs/) ; macOS AX gate |
| Flow (WATCH ONLY) | READ: pixel-only. CLICK/TYPE: **NONE**. | N/A. | No published extension/automation protocol. | matrix row Flow (https://www.ekioh.com/flow/) |
| WebPositive (WATCH ONLY, Haiku-only) | N/A on macOS (Haiku app). On macOS: NONE. | N/A. | Not a macOS target; no drive API. | matrix row WebPositive (https://www.haiku-os.org/docs/userguide/en/applications/webpositive.html) |
| Chromium-based browsers generally (context, not WATCH ONLY except note): Chrome/Edge/Brave/Arc/Dia/Vivaldi/Opera/… | READ: AX tree *may* expose content when accessibility enabled (Chromium `AXManualAccessibility`/AX enablement behavior) — **conditional**. CLICK/TYPE: possible via macOS Accessibility/UI scripting when elements exposed and permission granted — **best-effort, brittle, not page-semantic-stable**. Pixel screenshot always possible. | Accessibility permission; Automation permission; target app must expose AX nodes; may require app focus. | Not a supported web automation contract; element identity unstable; no CDP/network/frame power. | macOS AX gate https://support.apple.com/en-in/guide/mac-help/mh43185/mac ; matrix §9 notes content-script/OS limits; Chromium AXManualAccessibility behavior is implementation-known but UNVERIFIED here as Apple-supported contract (no primary Apple doc). |
| Safari (macOS, WebKit; LIMITED in matrix) | READ: via AppleScript `do JavaScript` in Safari when "Allow JavaScript from Apple Events" enabled (DOM read/execute) — **conditional**. CLICK/TYPE: JS-driven click/type via same path (synthetic) OR AX/UI scripting — **conditional/brittle**. Also safaridriver/WebDriver is launched-session (see below). | Enable Develop > Allow JavaScript from Apple Events (Safari setting); Accessibility/Automation grants for UI scripting; for WebDriver use safaridriver enable/Remote Automation. | Not an attach-to-user-session debugger; JS-from-Apple-Events is powerful but requires explicit user setting and is Safari-specific. | matrix row Safari/macOS + §4 (https://webkit.org/blog/6900/webdriver-support-in-safari-10/, Apple dev settings ref in matrix) ; AX gate |

**macOS summary (honest):** For WATCH ONLY browsers, the only universal capability is **pixel screenshot READ (no structure)**. Structured READ/CLICK/TYPE is at best **conditional OS accessibility/UI-scripting** behind user TCC grants and depends on whether the app exposes AX elements; it is brittle and not equivalent to browser driving. No silent fake: do not claim DOM read/click/type unless AX/JS-Apple-Events path is actually enabled and verified per target.

## 2) Android best-effort (adb + uiautomator dump, scrcpy injection)

### Platform gates
- **adb** requires developer options + USB debugging (or wireless debugging) and device authorization; commands run via adb shell / `uiautomator dump` / `input` / `screencap`. Source: https://developer.android.com/tools/adb
- **UIAutomator (testing framework)** can inspect UI hierarchy and interact with UI elements; on-device `uiautomator dump` exposes a view hierarchy XML for accessible nodes. Works when nodes are accessible; web content inside browsers may appear as coarse accessibility nodes depending on browser/WebView accessibility. Source: https://developer.android.com/training/testing/other-components/ui-automator (notes accessibility-node based element finding / wait / interaction model).
- **scrcpy** (third-party tool, not an Android/Google product) provides display/control injection over adb; can inject taps/keys but is **pixel/coordinate or HID-input oriented**, not semantic DOM. (UNVERIFIED here with primary vendor doc beyond common usage; treat as injection-capable with adb grant.)

### Android rows (per brief)

| Row | Best capability (Android best-effort) | Switch / grant needed | Wall / reason | Sources |
|---|---|---|---|---|
| Chrome (Android app; no extensions) | READ: `adb shell uiautomator dump` can read accessibility/view hierarchy (structured UI nodes) — **conditional** (content exposure depends on accessibility tree). Pixel screenshot via adb/scrcpy. CLICK: adb input tap / uiautomator click on node / scrcpy tap — **conditional**. TYPE: adb input text / uiautomator setText / scrcpy key inject — **conditional** (focus/IME quirks). | Enable Developer options + USB/wireless debugging; authorize adb; device unlocked; for scrcpy run tool on host. | No extension/debugger attach to user Chrome session; WebView/CDP only for debuggable WebViews in-app contexts (matrix: Android WebView FULL* when started/debuggable) — not the normal user Chrome app. AX tree may be coarse for web content. | https://developer.android.com/tools/adb ; https://developer.android.com/training/testing/other-components/ui-automator ; matrix rows Chrome (Android no extensions) / Android WebView FULL* (debuggable) |
| Samsung Internet (Android; LIMITED) | READ: uiautomator dump / accessibility hierarchy — **conditional**. CLICK/TYPE: adb/uiautomator/scrcpy injection — **conditional**. No debugger API. | adb debugging enabled/authorized. | Proprietary extension subset, no documented debugger; best-effort is OS-level UI automation only. | matrix row Samsung Internet ; https://developer.android.com/tools/adb ; https://developer.android.com/training/testing/other-components/ui-automator |
| Firefox Android (Gecko; curated add-ons; LIMITED) | READ: uiautomator dump / accessibility hierarchy — **conditional**. CLICK/TYPE: adb/uiautomator/scrcpy — **conditional**. | adb debugging enabled/authorized. | No `chrome.debugger`; automation limited; OS-level only. | matrix row Firefox (Android curated add-ons) ; adb/UIAutomator sources above |

**Android summary:** Best-effort = **OS-level UI automation** (READ structure via accessibility dump when exposed; CLICK/TYPE via input injection) behind adb developer authorization. Not a web semantic/page-state driver, not attach to user's web session internals. Fragile across layouts/locales.

## 3) iOS wall (confirm)

| Row(s) | Best capability | Switch / grant needed | Wall / reason | Sources |
|---|---|---|---|---|
| Safari (iOS/iPadOS) (LIMITED) | READ: **no third-party AX tree access to Safari web content** / no WebDriver/CDP on device. Pixel screenshot possible only via OS/user mechanisms (manual) — not agent-controllable. CLICK/TYPE: **NONE** for third-party agent on device. Shortcuts can run user-defined shortcuts (URL scheme) but cannot arbitrarily read/control arbitrary web page DOM inside Safari as a third-party agent. | N/A (no supported path). | Apple platform wall: all browsers on iOS use WebKit; only Safari exposes extension point; on-device no safaridriver, no CDP, no attach. Automation only via XCTest/WebDriverAgent inside development-provisioned app context (not a general third-party browser-driving path). | matrix §4 "iOS is a single wall..." + row Safari iOS (`docs/research/browsers/01-engine-matrix.md`) ; Apple Shortcuts URL scheme scope https://support.apple.com/en-in/guide/shortcuts/apd624386f42/ios ; WebKit WebDriver blog (macOS safaridriver context, no iOS) https://webkit.org/blog/6900/webdriver-support-in-safari-10/ |
| Chrome / Firefox / Edge / other iOS browsers (Opera, Brave, DDG, Arc Search, Vivaldi, Comet, etc.) (WATCH ONLY) | READ/CLICK/TYPE: **NONE**. | N/A. | Mandatory WebKit on iOS; no extensions; no drive path. | matrix rows Chrome/Firefox/Edge iOS and "Other iOS browsers" ; matrix §9 |

**iOS confirmation:** No third-party agent can attach to/read DOM of Safari/other iOS browsers via AX/debugger. Shortcuts = user automation of shortcuts, not general web-page control. (Confirmed by matrix's Apple-cited constraints; no Apple doc found granting third-party Safari DOM AX access.)

## 4) Tor — design wall (confirmed)

- **Best capability:** NONE as supported page-driving. Pixel READ only at OS level (outside Tor support). Any OS-level AX/click/type is **unsupported/brittle and contrary to Tor guidance**.
- **Switch/grant:** none that makes it supported; OS Accessibility would be user-granted but does not remove Tor's anti-fingerprinting/unsupported stance.
- **Wall:** Tor Project explicitly discourages installing plugins/add-ons; Tor Browser is hardened for anonymity; adding automation/add-ons can deanonymize. No supported debugger/page-driving API.
- **Sources:** https://support.torproject.org/tor-browser/features/plugins/ ("Installing new add-ons ... strongly discouraged"; NoScript bundled; add-ons can harm privacy/security/make trackable) ; matrix row Tor Browser.

## 5) safaridriver --mcp verification (claimed surface)

**Claim to verify/dismiss:** "recent Safari builds expose an MCP server through `safaridriver --mcp`" (matrix §9 noted this as unverified and excluded).

**Finding: VERIFIED as a present safaridriver CLI surface on this macOS (Safari tooling installed); capability is an MCP stdio server that drives Safari via safaridriver's automation channel (launched/controlled session), not a CDP attach to an arbitrary user tab.**

Evidence (local, 2026-12-18, command receipts):
- `safaridriver --help` output includes: `--mcp                     Run as an MCP (Model Context Protocol) server using stdio transport. Reads JSON-RPC from stdin, writes to stdout.` and also `-b, --bidi ... WebDriver BiDi support`.
- `man safaridriver` states: `safaridriver -p port ... [--mcp]` and " ----mmccpp    Runs ssaaffaarriiddrriivveerr as an MCP (Model Context Protocol) server using a stdio transport..." ; "launches a Safari instance and exposes it for automation through the MCP protocol"; can combine with `--diagnose`; also selected implicitly via `safarimcp` symlink.

Interpretation (sourced): safaridriver drives Safari in an automation session (WebKit blog: safaridriver launches/hosts automation; Safari remote automation model). The MCP mode is a transport/mode on top of safaridriver's Safari automation (launched instance) — therefore **NOT** an attach-to-user's-already-open-window debugger and **not** a "full drive of the user's existing session" surface. It is a **launched-session automation** surface (LIMITED relative to Handcium's "attach to existing user window" definition) with MCP transport.

**Matrix correction note:** matrix §9 said "Nothing on Apple's developer documentation read for this brief mentions it..." — that was true for Apple developer web docs read then, but the local Apple-shipped `safaridriver` binary/man on macOS documents it. Recommend updating matrix note to: "safaridriver exposes `--mcp` (stdio MCP server, launched Safari automation session) per local `safaridriver --help`/man; still not an attach-to-existing-user-session API." 

Sources: local `safaridriver --help` (exit 0, 2026-12-18); local `man safaridriver`; https://webkit.org/blog/6900/webdriver-support-in-safari-10/.

## 6) Launched-session LIMITED rows — exact switches/grants (and paid-driver wall)

| Row | Best capability (launched-session) | Exact user switch / grant needed | Wall reason / notes | Sources |
|---|---|---|---|---|
| Firefox (Gecko) — WebDriver BiDi / Marionette (LIMITED) | READ/CLICK/TYPE/NAV: **FULL within a driver-launched Firefox session** via WebDriver BiDi / Marionette. No attach to user's existing window. (CDP removed in 141; 140 ESR can opt-in.) | Launch Firefox via geckodriver/Marionette (driver-controlled session). No special OS permission beyond running binary; for remote/BiDi use supported geckodriver/remote agent config. If attempting legacy CDP on ESR 140 only: set `remote.active-protocols` per Mozilla (ESR exception) — **version-specific**. | Not the user's existing session (state/cookies/logins not shared). CDP path retired (>=141); BiDi/Marionette are the supported protocols. | matrix row Firefox/ESR + §3 ; https://firefox-source-docs.mozilla.org/remote/index.html ; https://fxdx.dev/cdp-retirement-in-firefox/ (as cited in matrix) |
| GNOME Web (Epiphany) — WebKitWebDriver (LIMITED) | READ/CLICK/TYPE: **FULL within a driver-launched WebKitGTK/Epiphany session** (WebDriver). | Run `WebKitWebDriver` (or driver that uses it) to spawn/drive the browser; the embedding app must allow automation (WebKitGTK requirement). User must have webkit2gtk-driver/WebKitWebDriver installed. | Launched-session only; not attach to existing user window; Linux/WebKitGTK specific. | matrix row GNOME Web + §4 ; https://manpages.debian.org/testing/webkit2gtk-driver/WebKitWebDriver.1.en.html |
| Tauri — tauri-driver (LIMITED) | READ/CLICK/TYPE: **within a driver-launched Tauri app session** via tauri-driver / WebDriver. Windows & Linux: supported natively. macOS: no WKWebView driver tool available natively. | For Windows/Linux: install/use `tauri-driver` (and platform WebDriver e.g. msedgedriver on Win) per Tauri docs. For macOS: use CrabNebula's cross-platform fork of tauri-driver (paid API key required for macOS) OR use embedded WebDriver server (`tauri-plugin-wdio-webdriver` / WebdriverIO service) which works on macOS without external driver but is test-harness integration, not attach-to-user-app. | **Paid-driver wall on macOS (native tauri-driver path):** macOS has no WKWebView driver tool; CrabNebula fork requires paid API key for macOS. Also launched-session only; not the user's existing app window/state unless app is built/tested that way. | https://v2.tauri.app/develop/tests/webdriver/ (explicit: "driving tauri-driver directly... only Windows and Linux are supported on desktop, as macOS has no WKWebView driver tool available"; CrabNebula fork "paid API key required for macOS"; embedded WebDriver server works on macOS) |

## 7) Consolidated per-row best-effort table (requested rows)

| Row | Tier (matrix) | Best READ | Best CLICK | Best TYPE | Switch / grant | Wall reason | Sources |
|---|---|---|---|---|---|---|---|
| Safari (iOS/iPadOS) | LIMITED | NONE (no 3p DOM/AX) | NONE | NONE | none | iOS WebKit wall; no safaridriver/CDP/attach on device; only Safari ext point | matrix §4; Apple Shortcuts scope https://support.apple.com/en-in/guide/shortcuts/apd624386f42/ios |
| Chrome (iOS) | WATCH ONLY | NONE | NONE | NONE | none | mandatory WebKit; no extensions/drive | matrix row |
| Firefox (iOS) | WATCH ONLY | NONE | NONE | NONE | none | mandatory WebKit | matrix row |
| Edge (iOS) | WATCH ONLY | NONE | NONE | NONE | none | mandatory WebKit | matrix row |
| Other iOS browsers (Opera/Brave/DDG/Arc Search/Vivaldi/Comet etc.) | WATCH ONLY | NONE | NONE | NONE | none | mandatory WebKit; only Safari extension point | matrix row |
| Tor Browser | WATCH ONLY | pixel-only (OS screenshot) | NONE supported (OS AX/UI scripting conditional but unsupported/brittle) | NONE supported (conditional/brittle) | Accessibility grant if attempted; NOT supported by Tor | Tor policy discourages add-ons; anonymity/fingerprinting; no drive API | https://support.torproject.org/tor-browser/features/plugins/ |
| Midori | WATCH ONLY | pixel-only; structured UNVERIFIED | UNVERIFIED/conditional | UNVERIFIED/conditional | Accessibility/Automation grants | engine/API undocumented | matrix row Midori |
| Servo | WATCH ONLY | pixel-only | NONE (attach) | NONE | none | no consumer drive surface; servoshell WebDriver only launched | https://servo.org/ |
| Ladybird | WATCH ONLY | pixel-only | NONE (attach) | NONE | none | launched WebDriver/DevTools only; alpha | https://ladybird.org/posts/alpha/ |
| NetSurf | WATCH ONLY | pixel-only | NONE | NONE | none | no JS/automation API | https://www.netsurf-browser.org/about/ |
| Dillo | WATCH ONLY | pixel-only | NONE | NONE | none | no JS engine | https://dillo-browser.github.io/ |
| Neutralino | WATCH ONLY | pixel-only; AX conditional | conditional/brittle | conditional/brittle | Accessibility/Automation grants | no automation API; depends on OS webview | https://neutralino.js.org/docs/ |
| Flow | WATCH ONLY | pixel-only | NONE | NONE | none | no published automation protocol | https://www.ekioh.com/flow/ |
| WebPositive | WATCH ONLY | pixel-only (on Haiku) | NONE | NONE | N/A | Haiku-only; no drive API | https://www.haiku-os.org/docs/userguide/en/applications/webpositive.html |
| Firefox (launched-session) | LIMITED | YES (session) | YES (session) | YES (session) | launch via Marionette/BiDi driver; ESR 140 only opt-in for CDP | not user existing session; CDP retired >=141 | https://firefox-source-docs.mozilla.org/remote/index.html ; matrix §3 |
| GNOME Web (launched-session) | LIMITED | YES (session) | YES (session) | YES (session) | WebKitWebDriver; app must allow automation | launched session only | https://manpages.debian.org/testing/webkit2gtk-driver/WebKitWebDriver.1.en.html |
| Tauri (launched-session) | LIMITED | YES (session) | YES (session) | YES (session) | Win/Linux tauri-driver; macOS: CrabNebula fork (paid key) or embedded WebDriver server | macOS native driver unavailable; paid wall for CrabNebula on macOS; launched session | https://v2.tauri.app/develop/tests/webdriver/ |
| Safari macOS (context, LIMITED) | LIMITED | DOM via AppleScript JS (conditional) / AX conditional | conditional (JS/AX/UI scripting) | conditional | Enable "Allow JavaScript from Apple Events"; Accessibility/Automation grants; or safaridriver (launched) | not attach-to-existing-user-session debugger; user setting required | https://webkit.org/blog/6900/webdriver-support-in-safari-10/ ; matrix §4 |

## 8) Gaps / not fully verified (honest)

- **AXManualAccessibility / Chromium AX exposure on macOS for third-party agents:** inferred from Chromium behavior; no primary Apple/Chromium contract doc cited here proving reliable per-browser behavior. Marked conditional/UNVERIFIED.
- **Per-version macOS TCC prompt names** for AppleScript/System Events vs Accessibility: gate exists (Apple support doc) but exact per-OS prompt strings not enumerated.
- **scrcpy** primary spec/capability bounds not fetched from its official repo doc in this pass; treated as adb-based injection tool (common), UNVERIFIED as primary source here.
- **Apple "Allow JavaScript from Apple Events"** page was referenced by matrix; Apple developer page content not fully captured via fetch (JS-heavy) — matrix citation retained; WebKit blog corroborates Safari automation model.
- **iOS on-device screenshot/automation by third party:** no supported path found; XCTest/WDA is dev-provisioned app testing, not general browser control — consistent with matrix.
- **Midori engine** remains UNVERIFIED (carried from matrix).

## Bottom line (no silent fakes)

- **True "drive the user's existing page"** remains the FULL tier (Chromium debugger attach) only.
- **Launched-session drivers** (Firefox BiDi/Marionette, WebKitWebDriver, Tauri driver, safaridriver including `--mcp`) can READ/CLICK/TYPE but only in sessions they start/control, with explicit switches; Tauri on macOS has a paid-driver wall (CrabNebula) or needs embedded-server test integration.
- **WATCH ONLY rows**: best honest capability is pixel screenshot (READ pixels, no structure) plus **conditional/brittle OS-level AX/UI scripting** where accessibility is exposed and user-granted; on iOS this collapses to NONE for third-party agents. No DOM/control claim should be marketed as equivalent to browser driving.
