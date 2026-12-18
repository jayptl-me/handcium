# B3 — Native shell: Rust, Rune, and the mobile truth (research, 18 Dec 2026)

Ask (Jay, via brief B3): Handcium stops being "one extension for browsers". A native app,
"Rune and Rust native", must run on desktop and mobile and reach the same capabilities.
This file answers what a Rust app can actually reach on each platform before any plan
promises it. Research only; every capability claim cites crates.io, official docs, or an
Apple/Google developer page. UNVERIFIED marks anything no vendor page states.

Versions below were read from crates.io / official release pages on 18 Dec 2026.

## 1. Rune and the embedding alternatives

What `rune-rs` is today: an embeddable, dynamically typed scripting language and bytecode
VM written in Rust (crate `rune`, v0.14.2, last crates.io update 22 May 2026;
https://crates.io/crates/rune, https://github.com/rune-rs/rune, https://docs.rs/rune).

- Embedding: you add the crate, build a `Context`, compile scripts to a `Unit`, and run
  them in a `Vm` (https://docs.rs/rune). No C toolchain is involved; the crate graph is
  Rust crates (crates.io dependency list).
- Hot reload: an official book chapter exists — watch a scripts directory with `notify`,
  recompile changed units, rebuild the `Vm` per event (`PathReloader` example):
  https://rune-rs.github.io/book/hot_reloading.html. The same page states compiling a
  `Unit` and building a `RuntimeContext` is "much more expensive than calling a compiled
  function", so both must be reused between calls.
- Sandboxing: per the maintainer (udoprog) in issue #569 (Jun 2023,
  https://github.com/rune-rs/rune/issues/569): everything except memory usage can be
  sandboxed today — install only the builtin modules you want (none except `io` touch the
  environment), and scripts can be instruction-budgeted so the VM errors when a run
  exceeds its budget (example: `crates/rune-wasm`). Memory limits are NOT built in (as of
  that issue); whether that has changed since Jun 2023 is UNVERIFIED.
- Performance class: Rune is an interpreted bytecode VM for a dynamic language — the same
  class as embedded Lua/Python-style scripting, far below compiled native code. No vendor
  benchmark numbers were found; any specific speed figure is UNVERIFIED. Compare wasmtime
  below, which compiles to native machine code (https://docs.wasmtime.dev/).

| Option (version, 18 Dec 2026) | Embed cost | Startup | Safety | Ecosystem | Maintenance status |
|---|---|---|---|---|---|
| `rune` 0.14.2 | Low: pure-Rust crate, no C toolchain (crates.io/crates/rune) | Context/Unit build is the expensive part; reuse them (rune-rs.github.io/book/hot_reloading.html); per-call cost UNVERIFIED | Memory-safe VM; sandbox = minimal modules + instruction budget; memory limits not built in (issue #569, 2023; current status UNVERIFIED) | Small; own module system, serde-friendly (docs.rs/rune) | Active but slower cadence; last update 22 May 2026 (crates.io); primarily one maintainer (github.com/rune-rs/rune) |
| `wasmtime` 51.0.1 | High: large runtime crate, Cranelift codegen; compile-time cost UNVERIFIED (crates.io/crates/wasmtime) | JIT-compiles wasm to native machine code at runtime by default; AOT serialization supported for fast later starts (docs.wasmtime.dev) | Strongest: wasm verification + capability-based sandbox (WASI); repo describes it as "fast, secure, standards-compliant" (github.com/bytecodealliance/wasmtime) | Largest: any language that compiles to wasm | Very active, Bytecode Alliance governance (github.com/bytecodealliance/wasmtime) |
| `mlua` 0.12.2 (3 Oct 2026) | Low-medium: `vendored` feature builds Lua/LuaJIT from C source via `lua-src`/`luajit-src` (needs a C compiler), or link a system Lua (lib.rs/crates/mlua, crates.io/crates/mlua) | Lua state creation is cheap; no vendor numbers — UNVERIFIED | No built-in resource limits; sandboxing is manual discipline — UNVERIFIED by vendor docs | Huge: Lua/Luau ecosystem, async support (lib.rs/crates/mlua) | Active: 0.12.2, Oct 2026 (crates.io/crates/mlua) |
| `rquickjs` 0.11.0 | Medium: bundles QuickJS C sources via `rquickjs-sys` (needs a C compiler) (crates.io/crates/rquickjs-core, docs.rs/crate/rquickjs-sys) | QuickJS context creation; no vendor numbers — UNVERIFIED | QuickJS engine limits exist but wrapping discipline is on you — UNVERIFIED | JS language, but QuickJS is a small ES subset engine, not V8 — exact ES coverage UNVERIFIED | Active: 0.11.0 (~Oct 2026), rquickjs-sys 0.12.2 (crates.io) |
| `deno_core` 0.413.0 (21 Oct 2026) | Very high: depends on `rusty_v8`, which by default downloads a prebuilt V8 static library archive at build time (or `V8_FROM_SOURCE=1` builds V8 from source, very long) (github.com/denoland/rusty_v8 README, lib.rs/crates/deno_core) | V8 isolate creation is heavy; no vendor numbers — UNVERIFIED | Full V8 JS engine; not a security boundary by itself — UNVERIFIED | Full modern JS + `deno_core::extension!` op registration (lib.rs/crates/deno_core) | Very active: 0.413.0, Oct 2026 (crates.io/crates/deno_core) |

For this job (running user automation scripts inside a Rust-native app): Rune matches the
"Rune and Rust" order with the lowest embed cost and an official hot-reload story, but its
sandbox has no memory limit (issue #569). wasmtime is the choice if scripts must run
untrusted with a hard sandbox and near-native speed, at the cost of a wasm toolchain per
script language. mlua/rquickjs/deno_core only make sense if the script language itself
(Lua / JS) is a requirement — deno_core's V8 embed cost is the highest of the five.

## 2. Desktop shell

Webview facts per platform come from Tauri's own reference page
(https://v2.tauri.app/reference/webview-versions/): macOS = WKWebView (system WebKit,
updated with the OS); Windows = WebView2 (evergreen Chromium from Edge; preinstalled on
Win11, installer ensures it elsewhere); Linux = WebKitGTK (webkit2gtk 4.1 required by
Tauri v2; version depends on the distro — the inconsistency lives here, plus known
rendering differences vs WebView2, e.g. CSS `zoom`, WebGL/EGL issues:
https://v2.tauri.app/develop/debug/linux-graphics/). No bundled-webview fallback exists
on any of the three.

| Shell (version, 18 Dec 2026) | Webview on macOS / Windows / Linux | Inconsistency that creates | Cold start | Binary size | Native UI without a webview? |
|---|---|---|---|---|---|
| Tauri v2 (`tauri` 2.13.1, 12 Dec 2026) | WKWebView / WebView2 / WebKitGTK 4.1 — all system, none bundled (v2.tauri.app/reference/webview-versions/) | Linux WebKitGTK version skew + rendering diffs vs WebView2; Windows needs the WebView2 runtime present | System webview init on first window; numbers UNVERIFIED | Small: no browser engine bundled; Tauri's size page argues minimal bundles (v2.tauri.app/concept/size/); exact KB UNVERIFIED | No — the UI is web content in the system webview; Rust is the backend |
| `wry` 0.58.2 + `tao` 0.34 (the crates Tauri itself uses, via `tauri-runtime-wry`) | Same three system webviews (wry is the webview layer, tao the window layer) (crates.io/crates/wry, v2.tauri.app/release/) | Same skew as Tauri, but you own all integration and workarounds yourself | Same webview init; numbers UNVERIFIED | Small, similar to Tauri minus framework; UNVERIFIED | No — wry is a webview library by definition |
| `egui` 0.38.0 (1 Dec 2026) | None: native rendering via `egui-wgpu` (wgpu) or glow (github.com/emilk/egui, crates.io/crates/egui) | None from webviews; GPU-driver differences only | Fast (no webview init); numbers UNVERIFIED | Medium (wgpu stack); UNVERIFIED | Yes — pure native immediate-mode UI |
| `slint` 1.18.1 (21 Sep 2026) | None: own renderer (software/GL/Vulkan/Metal/D3D), compiles .slint markup to native code (lib.rs/crates/slint, crates.io/crates/slint) | None from webviews | Fast; numbers UNVERIFIED | Medium; UNVERIFIED | Yes — declarative native UI; also targets embedded/mobile |
| Dioxus 0.7.10 (0.8.0-alpha.4) desktop | Default desktop backend is wry → same system webviews (dioxuslabs.com/learn/0.7/guides/platforms/desktop/) | Same webview skew as Tauri | Webview init; UNVERIFIED | Small-medium; UNVERIFIED | Not by default; the Freya backend (below) is the native route |
| Freya 0.3.4 (0.5.0-rc.2) | None: native Skia renderer, no webview/HTML/CSS (crates.io/crates/freya, github.com/marc2332/freya) | None from webviews | Fast; UNVERIFIED | Medium-large (Skia); UNVERIFIED | Yes — but younger/less mature than egui/slint (UNVERIFIED maturity claims beyond release cadence) |
| GPUI 0.3.0 (9 Dec 2026) | None: GPU-accelerated native rendering (Metal / DX11 / Vulkan); powers Zed in production; web via wasm, iOS experimental (github.com/zed-industries/gpui, crates.io/crates/gpui) | None from webviews | Fast; UNVERIFIED | Medium; UNVERIFIED | Yes — but it is Zed's framework; docs/ecosystem outside Zed are thin (UNVERIFIED) |
| `iced` 0.14.0 | None: default native renderer is `iced_wgpu` (Vulkan/Metal/DX12/OpenGL) (github.com/iced-rs/iced, crates.io/crates/iced) | None from webviews | Fast; UNVERIFIED | Medium (wgpu); UNVERIFIED | Yes — Elm-style native UI; mobile support unofficial (UNVERIFIED) |

The split that matters: Tauri/wry/Dioxus-default render the UI inside the OS webview
(small binary, web tech, but per-OS webview skew), while egui/slint/Freya/GPUI/iced render
natively with zero webview (consistent pixels everywhere, but no web content hosting and
you give up HTML/CSS UI authoring).

## 3. Mobile reality — the important part

### iOS — what exists, what is sandboxed out, what needs a Mac, what needs a jailbreak

- A third-party app attaching to Safari or another app's WKWebView: NOT POSSIBLE. Each
  app's web content runs in its own isolated process/sandbox; there is no public API for
  cross-app webview attachment (Apple: "Enabling inspecting content in your apps",
  https://developer.apple.com/documentation/safari-developer-tools/enabling-inspecting-content-in-your-apps;
  WebKit app-bound domains, https://webkit.org/blog/10882/app-bound-domains/).
- `safaridriver` (WebDriver for Safari): EXISTS, built into macOS (Safari 10+). Automating
  Safari on iOS/iPadOS requires a connected Mac as the WebDriver host — it is not
  available on-device or to a third-party app
  (https://developer.apple.com/documentation/safari-developer-tools/webdriver,
  https://developer.apple.com/documentation/safari-developer-tools/ios-enabling-webdriver).
- Appium on iOS (XCUITest driver): EXISTS, but on a real device it needs a Mac with Xcode
  to build/sign WebDriverAgent; non-Mac hosts need a prebuilt signed WDA
  (https://github.com/appium/appium-xcuitest-driver/blob/master/docs/preparation/real-device-config.md).
- WebKit remote inspector: EXISTS — Safari's Develop menu on macOS inspects an iOS device
  over USB (Web Inspector enabled in Settings > Safari > Advanced). For your OWN app's
  WKWebView you must set `isInspectable = true` (required in release builds since iOS
  16.4 / macOS 13.3). It inspects only your own content or Safari — never another app's
  (https://developer.apple.com/documentation/safari-developer-tools/inspecting-ios,
  https://webkit.org/blog/13936/enabling-the-inspection-of-web-content-in-apps/).
- Jailbreak: anything beyond these public APIs (attaching to another app's process or
  webview) requires private APIs / a jailbroken device. No vendor page documents this —
  it is platform consensus, marked UNVERIFIED by vendor.

### Android — what exists, host vs on-device

- adb `forward` + CDP: EXISTS. `adb forward tcp:9222 localabstract:chrome_devtools_remote`
  exposes Chrome-on-Android's DevTools socket to a host over USB (USB debugging enabled):
  https://developer.chrome.com/docs/devtools/remote-debugging. Needs a desktop host
  running adb (wireless debugging still pairs with a host).
- WebView debugging: EXISTS for your OWN app's WebViews —
  `WebView.setWebContentsDebuggingEnabled(true)` (Android 4.4+), inspected via
  `chrome://inspect` on a desktop host:
  https://developer.android.com/develop/ui/views/layout/webapps/debug-chrome-devtools,
  https://developer.chrome.com/docs/devtools/remote-debugging/webviews. Still needs the
  host; a shipped app cannot DevTools-inspect itself on-device.
- UiAutomator: EXISTS — `adb shell uiautomator runtest <jar> -c <class>` drives any app's
  UI on the device, but launching it goes through adb, i.e. a host
  (https://developer.android.com/training/testing/other-components/ui-automator).
- Appium (UiAutomator2 driver): EXISTS; the Appium server runs on a host machine and
  drives the device over adb (https://appium.io/docs/en/latest/).
- On-device, no desktop, shipped-app ceiling: an `AccessibilityService` with
  `canRetrieveWindowContent` can READ other apps' window content and perform global
  actions (BACK/HOME/recents) with the user's grant
  (https://developer.android.com/guide/topics/ui/accessibility/service,
  https://developer.android.com/reference/android/accessibilityservice/AccessibilityService).
  That is the real ceiling: screen reading + global actions + full control of your own
  app (including a JS bridge into your own WebView via `addJavascriptInterface`).
  Attaching CDP to Chrome or another app's WebView from on-device is blocked by the app
  sandbox/SELinux (the `chrome_devtools_remote` socket is adb-reachable only) — vendor
  page for the socket mechanism is the Chrome remote-debugging doc above; the SELinux
  block itself is UNVERIFIED by a single vendor page.

### Rust on each mobile platform

- iOS: `cbindgen` generates C headers from Rust; the crate builds as `staticlib` and ships
  as an .xcframework inside a Swift Package — this is Mozilla application-services'
  documented, production pattern (used by Firefox iOS):
  https://github.com/mozilla/cbindgen, https://mozilla.github.io/application-services/book/design/swift-package-manager.html.
- Android: `cargo-ndk` (v4.1.2, https://crates.io/crates/cargo-ndk) builds Rust `.so`
  libraries per ABI into `jniLibs`; the `jni` crate
  (https://crates.io/crates/jni) provides the JNI bindings for Kotlin/Java calls.
- Tauri v2 mobile: STABLE since Tauri 2.0 (Oct 2024, https://v2.tauri.app/blog/tauri-20/);
  current `tauri` crate 2.13.1. Mobile apps use WKWebView (iOS) / Android System WebView
  with Swift/Kotlin native sides. Documented limitations: single window, no system tray,
  updater comes from app stores, sandboxed file access, thinner plugin support than
  desktop, Android main-thread constraints
  (https://v2.tauri.app/develop/plugins/develop-mobile/).

## 4. Transport — how a native app reaches browsers

| Transport | What it reaches | Desktop | Android | iOS — what breaks |
|---|---|---|---|---|
| (a) Native app speaks CDP itself | Chrome/Edge DevTools protocol: tabs, DOM, JS eval, network (chromedevtools.github.io/devtools-protocol) | Works: launch/attach Chrome with `--remote-debugging-port` | Works only tethered: adb forward to `chrome_devtools_remote` needs a host (developer.chrome.com/docs/devtools/remote-debugging) | Breaks completely: Safari/WKWebView expose no CDP; WebKit's remote inspector is a different Apple-only protocol over USB to a Mac, own-content only (developer.apple.com .../inspecting-ios) |
| (b) Extension + native messaging | The user's real daily browser profile, with extension APIs | Works: Chromium native messaging = registered host manifest + stdin/stdout JSON pipe (developer.chrome.com/docs/extensions/develop/concepts/native-messaging); Firefox desktop similar | Breaks: Chrome on Android supports no extensions at all (Chrome community + chromium-extensions group); Firefox Android extensions exist but native messaging is unsupported (Fenix issue #15904, discourse.mozilla.org) | Breaks mostly: Safari web extensions (iOS 15+) can message only their containing app via the Safari App Extension + shared App Group container — no Chromium-style external host, no live pipe, and the containing app cannot be woken from the extension on iOS (developer.apple.com/documentation/safariservices/messaging-between-the-app-and-javascript-in-a-safari-web-extension); the extension runs only inside Safari and cannot touch other apps' webviews |
| (c) Both | (a) where tethered/technical, (b) where the user's browser lives | Best coverage: extension for the daily driver, CDP for scripted/automated browsers | Extension leg dead (no extensions in Chrome Android); CDP leg works tethered | Both legs broken as above; only own-app WKWebView + the Safari-extension app-group drop remain |

Trade-off in one line: (b) reaches the user's real browser but dies on both mobile
platforms; (a) survives on Android only while tethered to a host and never exists on iOS;
(c) is the only honest desktop+Android story, and on iOS the ceiling is your own app.

## Decision table (end)

| Option | What it can reach | Platforms | Cold start | Binary size | Risk |
|---|---|---|---|---|---|
| Tauri v2 shell + transport (c) | System-webview UI + Rust backend; desktop browsers via extension native messaging + CDP; Android via adb-CDP tethered; iOS own WKWebView only | macOS/Win/Linux + iOS/Android (mobile stable since 2.0) | Webview init per launch; numbers UNVERIFIED | Small (no bundled engine; v2.tauri.app/concept/size/) | Linux WebKitGTK skew; WebView2 runtime dependency; mobile plugin maturity; iOS reach ceiling |
| wry + tao custom shell + transport (c) | Same reach as Tauri, hand-rolled | Desktop first; mobile means writing the WKWebView/Android-WebView glue yourself | Same webview init; UNVERIFIED | Small; UNVERIFIED | You own every integration bug and platform workaround |
| Native-renderer shell (egui 0.38 / iced 0.14 / slint 1.18 / GPUI 0.3 / Freya 0.3) + transport (c) | Fully native consistent UI; same browser reach as above via a separate transport process; no web content hosting inside the UI | Desktop solid; mobile support varies (slint yes, GPUI iOS experimental, egui/iced unofficial — UNVERIFIED per toolkit) | Fast, no webview init; UNVERIFIED | Medium (wgpu/Skia stacks); UNVERIFIED | No HTML/CSS UI; younger ecosystems; mobile story uneven |
| Scripting inside the app: Rune 0.14.2 | User automation scripts in-app, hot-reloaded, instruction-budgeted | Every platform the app runs on (pure Rust) | Context/Unit build reused; per-call UNVERIFIED | Small crate cost; UNVERIFIED | No built-in memory limit on scripts (issue #569); smaller ecosystem |
| Scripting inside the app: wasmtime 51.0.1 | Same, but scripts are wasm modules with a hard sandbox and native-speed execution | Every platform with a wasm toolchain per script language | JIT at runtime by default, AOT for fast start (docs.wasmtime.dev) | Large runtime; UNVERIFIED | Heaviest embed; script authoring needs wasm-target languages |

## Sources (vendor/primary only)

- Rune: https://crates.io/crates/rune · https://docs.rs/rune · https://rune-rs.github.io/book/hot_reloading.html · https://github.com/rune-rs/rune/issues/569 · https://github.com/rune-rs/rune
- wasmtime: https://crates.io/crates/wasmtime · https://docs.wasmtime.dev/ · https://github.com/bytecodealliance/wasmtime
- mlua: https://crates.io/crates/mlua · https://lib.rs/crates/mlua
- rquickjs: https://crates.io/crates/rquickjs-core · https://docs.rs/crate/rquickjs-sys
- deno_core / rusty_v8: https://crates.io/crates/deno_core · https://lib.rs/crates/deno_core · https://github.com/denoland/rusty_v8
- Tauri: https://v2.tauri.app/reference/webview-versions/ · https://v2.tauri.app/concept/size/ · https://v2.tauri.app/blog/tauri-20/ · https://v2.tauri.app/develop/plugins/develop-mobile/ · https://v2.tauri.app/develop/debug/linux-graphics/ · https://crates.io/crates/tauri · https://crates.io/crates/wry
- egui: https://crates.io/crates/egui · https://github.com/emilk/egui
- slint: https://crates.io/crates/slint · https://lib.rs/crates/slint
- Dioxus/Freya: https://dioxuslabs.com/learn/0.7/guides/platforms/desktop/ · https://crates.io/crates/dioxus · https://crates.io/crates/freya
- GPUI: https://github.com/zed-industries/gpui · https://crates.io/crates/gpui
- iced: https://github.com/iced-rs/iced · https://crates.io/crates/iced
- iOS: https://developer.apple.com/documentation/safari-developer-tools/webdriver · https://developer.apple.com/documentation/safari-developer-tools/ios-enabling-webdriver · https://developer.apple.com/documentation/safari-developer-tools/inspecting-ios · https://developer.apple.com/documentation/safari-developer-tools/enabling-inspecting-content-in-your-apps · https://webkit.org/blog/13936/enabling-the-inspection-of-web-content-in-apps/ · https://webkit.org/blog/10882/app-bound-domains/ · https://developer.apple.com/documentation/safariservices/messaging-between-the-app-and-javascript-in-a-safari-web-extension · https://github.com/appium/appium-xcuitest-driver/blob/master/docs/preparation/real-device-config.md
- Android: https://developer.chrome.com/docs/devtools/remote-debugging · https://developer.chrome.com/docs/devtools/remote-debugging/webviews · https://developer.android.com/develop/ui/views/layout/webapps/debug-chrome-devtools · https://developer.android.com/training/testing/other-components/ui-automator · https://developer.android.com/guide/topics/ui/accessibility/service · https://developer.android.com/reference/android/accessibilityservice/AccessibilityService · https://appium.io/docs/en/latest/
- Transport: https://chromedevtools.github.io/devtools-protocol/ · https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging · https://discourse.mozilla.org/t/addon-with-optional-native-messaging-permission-will-it-install/98511
- Rust mobile: https://github.com/mozilla/cbindgen · https://mozilla.github.io/application-services/book/design/swift-package-manager.html · https://crates.io/crates/cargo-ndk · https://crates.io/crates/jni

Not verified (no vendor page found, do not quote as fact): all cold-start and binary-size
numbers; Rune memory-limit status after Jun 2023; QuickJS ES coverage; SELinux block on
on-device CDP; jailbreak requirement (platform consensus); per-toolkit mobile maturity
beyond release cadence.
