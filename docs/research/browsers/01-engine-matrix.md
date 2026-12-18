# Browser and engine compatibility matrix

Research only. Sources read 17-18 Dec 2026. Every row carries a URL. Where two sources disagree the row or the family section cites both.

**How the last column reads.** It answers one question: what can a product that drives a *real* browser do here?

| Value | Meaning |
|---|---|
| **FULL** | Attaches to the browser the user already has open, through an extension API that reaches the Chrome DevTools Protocol. Arbitrary JS, network interception, DOM, input, navigation. |
| **FULL\*** | Same power, but only in a process the driver itself started with a debugging port or an automation flag. No attach to an already-running window. |
| **LIMITED** | Can touch the page only through content scripts (DOM read/write, no DevTools domains), or only inside a session the driver launched (WebDriver / WebKitWebDriver / tauri-driver). |
| **WATCH ONLY** | No page-driving API that a third party can hold. Reading pixels, accessibility trees or user-level scripting at best. |

**One inference rule, stated once.** Where a browser is a Chromium or Gecko fork and the vendor does not document its extension behaviour, the row says so and the cell is inherited from the engine, not from a vendor page. Those cells are marked "(engine-inherited)".

---

## 1. The matrix

| Browser | Engine and shipper | Extension system | Page-driving API | Native messaging | Mobile presence | Open source | What a driver can do | Source |
|---|---|---|---|---|---|---|---|---|
| Chrome | Blink + V8, Google | MV3; MV2 disabled everywhere 24 Jul 2025, removed from the store 31 Aug 2026 | `chrome.debugger` → CDP, full domain set, one client per tab | Yes: `nativeMessaging` permission + host manifest | Android and iOS apps; extensions on neither | Chromium is OSS; Chrome is not | FULL | [Chrome debugger API](https://developer.chrome.com/docs/extensions/reference/api/debugger) |
| Chromium | Blink + V8, Chromium project | MV3; MV2 legacy builds only | `chrome.debugger` → CDP | Yes, `~/Library/Application Support/Chromium/NativeMessagingHosts` per Chrome doc | Desktop only | Yes | FULL | [chromium.org](https://www.chromium.org/Home/) |
| Edge | Blink + V8, Microsoft | MV3; Chrome-compatible API surface | `chrome.debugger` → CDP | Yes; Edge documents its own registry keys and paths | Android (extensions arrived via Kiwi's code, Canary first); iOS has none | Edge is not; Chromium underneath is | FULL | [Edge native messaging](https://learn.microsoft.com/en-us/microsoft-edge/extensions/developer-guide/native-messaging) |
| Brave | Blink + V8, Brave Software | MV3; installs from Chrome Web Store | `chrome.debugger` (engine-inherited) | Yes, Brave's own user-data dir, Chrome layout (engine-inherited) | Android and iOS apps; no extensions on either | Yes (brave-core) | FULL | [brave-browser repo](https://github.com/brave/brave-browser) |
| Arc | Blink + V8, The Browser Company | Chrome extensions install and run | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | Arc Search on iOS is WebKit, no extensions | No | FULL | [arc.net](https://arc.net/) |
| Dia | Blink + V8, The Browser Company | MV3; this is what Handcium ships against today | `chrome.debugger` (in production use by this project) | Chromium layout (not vendor-documented) | macOS and Windows | No | FULL | [diabrowser.com](https://www.diabrowser.com/) |
| Vivaldi | Blink + V8, Vivaldi Technologies | Chrome extensions from the Web Store | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | Android app, no extensions; iOS none | No (Chromium is) | FULL | [Vivaldi help: extensions](https://help.vivaldi.com/desktop/extensions/extensions/) |
| Opera | Blink + V8, Opera | Chrome-compatible API; MV3 contested — see §8 | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | Android app, no extensions; iOS none | No | FULL | [dev.opera.com/extensions](https://dev.opera.com/extensions/) |
| Opera GX | Blink + V8, Opera | Chrome-compatible API | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | No | No | FULL | [opera.com/gx](https://www.opera.com/gx) |
| Yandex Browser | Blink + V8, Yandex | Chrome-compatible API plus its own store | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | Android and iOS apps | No | FULL | [browser.yandex.com](https://browser.yandex.com/) |
| Naver Whale | Blink + V8, Naver | Chrome-compatible API plus Whale store | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | Android and iOS apps | No | FULL | [whale.naver.com](https://whale.naver.com/en/) |
| Ulaa | Blink + V8, Zoho | Chrome-compatible API | `chrome.debugger` (engine-inherited) | Chromium layout (not vendor-documented) | Windows, macOS, Linux, Android, iOS | No | FULL | [ulaa.com](https://www.ulaa.com/) |
| Samsung Internet | Blink, Samsung | Its own system: APIs "carefully selected from Chrome extensions and WebExtensions", Galaxy Store approval | No debugger documented; DOM-level through the curated subset | Not documented | Android only | No | LIMITED | [Samsung extension guide](https://developer.samsung.com/internet/android/extension-guide.html) |
| DuckDuckGo browser | Windows: CEF (Chromium). macOS/iOS: WebKit | Only password-manager extensions, via Chrome Web Store | None practical; the CEF Windows build is the only Chromium surface | No | Android and iOS apps | macOS/iOS browser partly OSS | LIMITED | [DDG: third-party extensions](https://duckduckgo.com/duckduckgo-help-pages/passwords-autofill/adding-third-party-extensions) |
| Electron | Blink + V8, OpenJS Foundation | Subset of the Chrome API, mainly DevTools extensions; unpacked only, no `.crx` | CDP over `--remote-debugging-port` | n/a (no extension install path in most apps) | Desktop | Yes | FULL\* | [Electron: Chrome Extension Support](https://www.electronjs.org/docs/latest/api/extensions) |
| CEF (Chromium Embedded Framework) | Blink + V8, CEF project | None exposed to embedders | CDP over `--remote-debugging-port` | n/a | Desktop and embedded | Yes | FULL\* | [CEF repo](https://github.com/chromiumembedded/cef) |
| Firefox | Gecko + SpiderMonkey, Mozilla | MV2 + MV3 (MV3 since 109); MV3 has no `background.service_worker` | No `chrome.debugger` namespace at all; WebDriver BiDi + Marionette, and CDP removed in 141 | Yes, same API, manifest key `allowed_extensions` | Android with curated add-ons; iOS is WebKit, no add-ons | Yes | LIMITED | [MDN manifest_version](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/manifest.json/manifest_version) / [CDP retirement](https://fxdx.dev/cdp-retirement-in-firefox/) |
| Firefox ESR | Gecko, Mozilla | Same as Firefox | 140 ESR still allows opting into CDP | Yes | Same as Firefox | Yes | LIMITED | [Firefox for Enterprise](https://www.mozilla.org/en-US/firefox/enterprise/) |
| Tor Browser | Gecko (ESR) plus Tor patches, Tor Project | Add-ons installable from AMO but "strongly discouraged"; NoScript ships in | None supported; fingerprinting surface is the point | Yes in principle, not a supported path | Android app exists | Yes | WATCH ONLY | [Tor: plugins and add-ons](https://support.torproject.org/tor-browser/features/plugins/) |
| LibreWolf | Gecko, LibreWolf project | MV2 + MV3 (engine-inherited) | WebDriver BiDi / Marionette | Yes (engine-inherited) | No | Yes | LIMITED | [librewolf.net](https://librewolf.net/) |
| Waterfox | Gecko, Waterfox | MV2 + MV3 (engine-inherited) | WebDriver BiDi / Marionette | Yes (engine-inherited) | Android app | Yes | LIMITED | [waterfox.com](https://www.waterfox.com/) |
| Floorp | Gecko, Floorp project | MV2 + MV3 (engine-inherited) | WebDriver BiDi / Marionette | Yes (engine-inherited) | No | Yes | LIMITED | [floorp.app](https://floorp.app/) |
| Zen | Gecko, Zen Browser project | Firefox extensions (engine-inherited) | WebDriver BiDi / Marionette | Yes (engine-inherited) | No | Yes | LIMITED | [zen-browser.app](https://zen-browser.app/) |
| Mullvad Browser | Gecko ESR, Mullvad with Tor Project | Firefox extensions (engine-inherited), hardened defaults | WebDriver BiDi / Marionette | Yes (engine-inherited) | No | Yes | LIMITED | [mullvad.net/browser](https://mullvad.net/en/browser) |
| Safari (macOS) | WebKit + JavaScriptCore, Apple | Safari Web Extensions, packaged as an app extension; MV2 and MV3 with keys ignored where unsupported | No debugger namespace; safaridriver (launches its own session); AppleScript JS with "Allow JavaScript from Apple Events" | No native-messaging API; the extension messages its containing app | n/a | WebKit is OSS; Safari is not | LIMITED | [Apple: Safari web extensions](https://developer.apple.com/documentation/safariservices/safari-web-extensions) |
| Safari (iOS/iPadOS) | WebKit + JavaScriptCore, Apple | Same extensions, since iOS 15 | None on device: no safaridriver, no CDP | Containing-app handlers only | iOS and iPadOS | No | LIMITED | [Safari web extensions](https://developer.apple.com/documentation/safariservices/safari-web-extensions) |
| Chrome (iOS) | WebKit, mandated by Apple | None | None | No | iOS | No | WATCH ONLY | [Google support thread](https://support.google.com/chrome/thread/308490826/extensions-on-chrome-for-ios) |
| Firefox (iOS) | WebKit, mandated by Apple | None | None | No | iOS | Yes | WATCH ONLY | [Firefox mobile iOS](https://www.mozilla.org/en-US/firefox/browsers/mobile/ios/) |
| Edge (iOS) | WebKit, mandated by Apple | None | None | No | iOS | No | WATCH ONLY | [Edge mobile](https://www.microsoft.com/en-us/edge/mobile) |
| Other iOS browsers (Opera, Brave, DDG, Arc Search, Vivaldi, Comet) | WebKit, mandated by Apple | None; only Safari's own extension point exists | None | No | iOS | Mixed | WATCH ONLY | [App Review Guidelines](https://developer.apple.com/app-store/review/guidelines/) |
| Orion | WebKit plus Kagi's own WebExtensions implementation | Chrome, Firefox and Safari extensions; about 70% of APIs | DOM only: the `debugger` namespace is "not registered" in Kagi's own coverage data | Containing-app handlers | macOS and iOS | No | LIMITED | [Orion macOS extensions](https://help.kagi.com/orion/browser-extensions/macos-extensions.html) / [API coverage](https://help.kagi.com/orion/browser-extensions/webext-api-coverage.html) |
| SigmaOS | WebKit, SigmaOS | Its FAQ answers "Does SigmaOS have Chrome Extensions? Yes!" | DOM only; no debugging protocol documented | Not documented | macOS | No | LIMITED | [sigmaos.com](https://sigmaos.com/) |
| GNOME Web (Epiphany) | WebKitGTK, GNOME | Partial WebExtensions support | WebKitWebDriver, in a session the driver launches | No | Linux | Yes | LIMITED | [apps.gnome.org/Epiphany](https://apps.gnome.org/Epiphany/) / [WebKitWebDriver](https://manpages.debian.org/testing/webkit2gtk-driver/WebKitWebDriver.1.en.html) |
| Midori | UNVERIFIED — Astian's page does not name the engine; third parties report Electron, older builds were WebKitGTK | The product page talks about needing extensions for ad blocking, without naming a format | None documented | No | Windows, Linux, Android | Yes, "public and auditable" per Astian | WATCH ONLY | [Astian Midori](https://astian.org/midori-browser/) |
| WebPositive | WebKit (WebKitLegacy), Haiku | None | None | No | Haiku only | Yes | WATCH ONLY | [Haiku user guide](https://www.haiku-os.org/docs/userguide/en/applications/webpositive.html) |
| Servo | Servo, Rust, Linux Foundation-hosted | None | Experimental WebDriver in `servoshell` only | No | No | Yes | WATCH ONLY | [servo.org](https://servo.org/) |
| Ladybird | LibWeb + LibJS, Ladybird project | None shipped; preliminary extension work reported, not in the alpha post | WebDriver and the Firefox DevTools protocol, in a session it launches | No | No | Yes | WATCH ONLY | [Ladybird alpha post](https://ladybird.org/posts/alpha/) |
| Flow | Flow, Ekioh | None | None published | No | TV and embedded | No | WATCH ONLY | [ekioh.com/flow](https://www.ekioh.com/flow/) |
| Pale Moon | Goanna (Gecko fork), Moonchild | Legacy XUL/overlay add-ons only; no WebExtensions | None documented; privileged add-ons run with chrome access | No | No | Yes | LIMITED | [palemoon.org](https://www.palemoon.org/) |
| Basilisk | Goanna, Moonchild | Legacy XUL add-ons | None documented | No | No | Yes | LIMITED | [basilisk-browser.org](https://basilisk-browser.org/) |
| NetSurf | NetSurf's own engine, NetSurf project | None | None | No | RISC OS, AmigaOS, Linux | Yes | WATCH ONLY | [netsurf-browser.org](https://www.netsurf-browser.org/about/) |
| Falkon | QtWebEngine (Chromium), KDE | QML/Python plugins; no `chrome.*` API | CDP via `QTWEBENGINE_REMOTE_DEBUGGING` or `--remote-debugging-port` | No | No | Yes | FULL\* | [falkon.org](https://www.falkon.org/) / [Qt WebEngine features](https://doc.qt.io/qt-6/qtwebengine-features.html) |
| Konqueror | QtWebEngine, KDE | None of its own | CDP via the same QtWebEngine flag | No | No | Yes | FULL\* | [apps.kde.org/konqueror](https://apps.kde.org/konqueror/) |
| Dillo | Dillo's own engine (FLTK), Dillo project | None | None; no JavaScript engine | No | Linux and BSD | Yes | WATCH ONLY | [dillo-browser.github.io](https://dillo-browser.github.io/) |
| WebView2 | Blink + V8, Microsoft | None | CDP via `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` or the AdditionalBrowserArguments policy | n/a | Windows only | Runtime is proprietary; Chromium is OSS | FULL\* | [Debug WebView2 apps](https://learn.microsoft.com/en-us/microsoft-edge/webview2/how-to/debug-visual-studio-code) |
| WKWebView | WebKit + JavaScriptCore, Apple | None | No CDP; Web Inspector attach for inspection, XCTest for app-owned automation | n/a | iOS, iPadOS, macOS | WebKit is OSS | LIMITED | [Apple WKWebView](https://developer.apple.com/documentation/webkit/wkwebview) |
| WebKitGTK | WebKit, WebKit project | Only in the browser layer above it (Epiphany), not for embedders | WebKitWebDriver, and the app must allow automation | No | Linux | Yes | LIMITED | [WebKitWebDriver(1)](https://manpages.debian.org/testing/webkit2gtk-driver/WebKitWebDriver.1.en.html) |
| Android WebView | Blink (System WebView), Google | None | CDP through `adb forward` to the WebView's devtools socket | n/a | Android | AOSP is OSS | FULL\* | [Debug Android WebViews](https://developer.chrome.com/docs/devtools/remote-debugging/webviews/) |
| Tauri | WebView2, WKWebView or WebKitGTK depending on OS | None | `tauri-driver`: Windows and Linux only; macOS has "no WKWebView driver tool available" | No | Desktop, plus mobile apps | Yes | LIMITED | [Tauri WebDriver](https://v2.tauri.app/develop/tests/webdriver/) |
| Neutralino | The OS webview (WebView2, WKWebView, WebKitGTK) | None | None documented | No | Desktop | Yes | WATCH ONLY | [neutralino.js.org](https://neutralino.js.org/docs/) |

---

## 2. Blink and the Chromium family

One extension system, one debugger surface, many vendors. Sixteen of the fifty rows sit here, and they are the only rows where a product can attach to a session the user already owns without asking them to relaunch anything.

**The debugger surface.** `chrome.debugger` is the single extension API that hands an extension the DevTools Protocol. It is not a standardised WebExtensions namespace: MDN's browser-compat-data has no `debugger` file at all, and MDN's API index does not list it, which is why every non-Chromium row below reads "no debugger". Chrome's own reference page is the normative description ([developer.chrome.com](https://developer.chrome.com/docs/extensions/reference/api/debugger)). Three constraints worth carrying into any design conversation: a tab can hold one debugger client at a time, an already-attached client (an open DevTools window, for instance) blocks a second attach, and an attached debugger keeps an MV3 service worker alive, which is what stops the worker being torn down mid-run.

**Manifest V3 is now the only lane.** Chrome disabled MV2 everywhere on 24 Jul 2025 with Chrome 138 and removed the remaining MV2 extensions from the Web Store on 31 Aug 2026 ([timeline](https://developer.chrome.com/docs/extensions/develop/migrate/mv2-deprecation-timeline)). Edge, Brave, Vivaldi, Opera, Yandex, Whale, Ulaa, Arc and Dia all inherit that direction; only Opera's own compatibility data still disagrees (see §8).

**Forks that are not documented.** Arc, Dia, Vivaldi, Opera, Opera GX, Yandex, Whale and Ulaa run Chromium's extension engine with their own stores and shells. None of them publishes a native-messaging manifest location. The Chromium convention is `<user-data-dir>/NativeMessagingHosts/` on macOS and Linux plus a `HKCU\Software\<vendor>\NativeMessagingHosts\<name>` key on Windows, and Edge's documentation confirms the pattern explicitly, naming both `Microsoft\Edge` and `Chromium` registry roots. Treat the eight vendor cells as engine-inherited until a vendor page says otherwise.

**Dia matters because Handcium already lives there.** The shipped extension is MV3 with the `debugger` permission and host permissions covering `127.0.0.1:9777` and both web schemes ([extension/manifest.json](../../extension/manifest.json)). That is direct, running evidence that Chrome-family debugger attach works in Dia, and it is the only row in this table with production proof behind the FULL rating.

**Mobile inside the Chromium family is three different stories.** Chrome for Android has no extension support and Google's position on the chromium-extensions list is that there are still no plans for it ([thread](https://groups.google.com/a/chromium.org/g/chromium-extensions/c/tCUm3kceybk)). Samsung Internet solved it differently: its own extension format, a curated subset of Chrome and WebExtensions APIs chosen for the mobile environment, and Galaxy Store review before anything ships ([Samsung developer](https://developer.samsung.com/internet/android/extension-guide.html)). Edge for Android took a third route, absorbing the extension code from Kiwi Browser after Kiwi was archived in January 2025 and discontinued ([Android Police](https://www.androidpolice.com/kiwi-browser-dead-as-a-dodo/), [Android Authority](https://www.androidauthority.com/kiwi-browser-shutting-down-3519510/)); Kiwi itself is dead, its repo archived, and it should not be planned around.

**DuckDuckGo is a hybrid and is easy to mis-file.** The Windows browser moved off WebView2 onto CEF specifically to enable extension support, and even then only password-manager extensions are accepted; macOS and iOS versions are WebKit and accept password managers through the macOS 15.4 path ([DDG help](https://duckduckgo.com/duckduckgo-help-pages/passwords-autofill/adding-third-party-extensions)). Not a page-driving target on any platform.

**Electron and CEF are Chromium content, not Chromium the browser.** Electron supports "a subset of the Chrome Extensions API, primarily to support DevTools extensions", loads unpacked extensions only, and installs them per-session ([Electron docs](https://www.electronjs.org/docs/latest/api/extensions)). CEF exposes no browser-extension API to embedders at all; its README's "JavaScript extensions" means V8 bindings, not extensions. Both are drivable the other way round, through a started process with a remote-debugging port.

## 3. Gecko and the Firefox family

Eight rows, one engine, and the decisive fact: **there is no `chrome.debugger` equivalent.** Firefox has never shipped a namespace that attaches to the browser's own protocol from inside an extension. MDN's compat data has no `debugger` entry, and the WebExtensions API index contains no such namespace. A Firefox extension can read and write the DOM through content scripts, watch the network with `webRequest`, and message a native process, but it cannot open a DevTools session on the user's tab.

**CDP is gone, BiDi is the path, and the timing is precise.** Mozilla deprecated experimental CDP support in Firefox 129 and removed it in Firefox 141; Firefox 140 ESR still allows opting in with the `remote.active-protocols` preference, which is the transitional escape hatch Mozilla itself recommends ([fxdx.dev](https://fxdx.dev/cdp-retirement-in-firefox/), [Firefox 141 notes](https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/141)). The supported automation protocols are WebDriver BiDi, specified by the W3C ([spec](https://www.w3.org/TR/webdriver-bidi/)), and Marionette. Both drive a Firefox the driver started, not the window the user has open.

**MV3 differs from Chromium's MV3 in ways that bite.** Firefox supports MV3 from 109, but `background.service_worker` is recorded as unsupported and Firefox keeps event pages; `scripting` arrived in 102, and `tabs`, `windows`, `runtime`, `cookies` and `webNavigation` are all present ([MDN compat data](https://github.com/mdn/browser-compat-data/blob/main/webextensions/manifest/manifest_version.json)). A manifest that names a service worker will not run unchanged.

**Native messaging is the same API with a different key.** Firefox uses the identical `connectNative`/`sendNativeMessage` calls, but the host manifest's allow-list key is `allowed_extensions` rather than Chrome's `allowed_origins` ([MDN](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging)). This is the usual way a Firefox bridge reaches a local process that speaks BiDi.

**The forks inherit all of it.** LibreWolf, Waterfox, Floorp, Zen and Mullvad Browser are Gecko builds; they take MV2 and MV3 from upstream and inherit the missing debugger, the BiDi protocol and the native-messaging shape. None of the five documents a deviation, so their rows are engine-inherited. Waterfox and Mullvad run mobile or hardened variants; none of the five ships a debugging protocol of its own.

**Tor Browser is watch-only by policy, not by accident.** Tor's support pages answer the question directly: installing plugins or add-ons beyond the bundled NoScript "is strongly discouraged because they can harm your privacy, weaken security, and make you easier to track" ([Tor support](https://support.torproject.org/tor-browser/features/plugins/)). A page-driving product has no supported way in, and adding one changes what the browser is for.

## 4. WebKit and the Safari family

Eleven rows. This is where the brief's warning about "a Safari path Apple forbids" lands, and the answer is more specific than "forbidden": Apple allows a Safari web extension to read and write the DOM, and does not allow it to open a debugging session.

**What Safari web extensions are.** An app extension, packaged in an Xcode project, distributed inside a Mac, iOS or visionOS app; available in Safari 14+ on macOS, iOS 15+, visionOS 1+, and in Mac web apps from macOS 15 ([Apple](https://developer.apple.com/documentation/safariservices/safari-web-extensions)). MV2 and MV3 are both read, with unknown keys and unknown JavaScript APIs silently ignored rather than refused, which is Apple's own documented behaviour: "Safari ignores any unsupported JavaScript APIs" and "Safari web extensions ignore any unsupported manifest keys" ([Apple compatibility doc](https://developer.apple.com/documentation/safariservices/assessing-your-safari-web-extension-s-browser-compatibility)). So a Chromium manifest does convert, and the parts that matter for driving silently disappear unless they are tested for.

**No debugger.** Safari's API surface has no attach namespace; Apple's compatibility document never mentions one, and the `debugger` namespace is marked "na" for Safari in Kagi's cross-browser table. The strongest statement available is Apple's own enumeration plus the absence, which is why the row says "no debugger namespace" rather than quoting a prohibition sentence.

**Three legitimate ways to move a Safari page, all limited.** First, `safaridriver`, Apple's WebDriver implementation, which needs Develop > Allow Remote Automation and a one-time `safaridriver --enable` with an administrator password, and which launches its own Safari session rather than attaching ([WebKit blog](https://webkit.org/blog/6900/webdriver-support-in-safari-10/)). Second, AppleScript with Develop > Allow JavaScript from Apple Events enabled, which runs JavaScript on the current page ([Apple developer settings](https://developer.apple.com/documentation/safari-developer-tools/developer-settings)). Third, from Safari 26 onward, web extensions can ride inside a WebDriver session, which is new: "Added support for web extensions in WebDriver" ([Safari 26 release notes](https://developer.apple.com/documentation/safari-release-notes/safari-26-release-notes)). That last item is the only official path by which an extension the user has installed participates in a driven session.

**Native messaging does not exist on Safari in the Chrome or Firefox sense.** A Safari web extension talks to native code inside its own containing app through `NSExtension` message handlers. There is no host manifest, no `connectNative`, and no browser-side registry of external hosts.

**iOS is a single wall with one door.** Every browser on iOS is WebKit because the App Store requires it; only Safari exposes the extension point, and only Safari's extensions can reach pages. Chrome, Firefox, Edge, Opera, Brave, DuckDuckGo and Arc Search on iOS therefore have no extensions and no drive path at all. On the device there is no `safaridriver`, no CDP and no attach; the only automation is XCTest or WebDriverAgent inside a development provisioning profile, which is an app-testing tool rather than a browser-driving one.

**Orion is the most interesting WebKit row and it is not a debugger.** Kagi implemented WebExtensions on top of WebKit by hand, supports Chrome, Firefox and Safari extension packages, and states coverage of about 70% of the APIs ([Orion docs](https://help.kagi.com/orion/browser-extensions/macos-extensions.html)). Its own coverage data marks the `debugger` namespace `notreg` — "namespace not registered" — for both `orion_macos` and `orion_ios`, with no evidence path, while `tabs` carries a `yes` with a source-file reference. That is as close to a vendor saying "no" as this research found.

**SigmaOS claims Chrome extensions in its FAQ** and runs WebKit underneath ([sigmaos.com](https://sigmaos.com/)); no documentation of a debugging protocol exists, so it is limited to DOM work.

**GNOME Web, WebKitGTK and WebPositive are three different WebKit surfaces.** Epiphany supports a partial WebExtensions set and can be automated with WebKitWebDriver; WebKitWebDriver itself spawns the browser it drives and needs the embedding app to allow automation ([WebKitWebDriver(1)](https://manpages.debian.org/testing/webkit2gtk-driver/WebKitWebDriver.1.en.html), [Igalia write-up](https://blogs.igalia.com/carlosgc/2017/09/09/webdriver-support-in-webkitgtk-2-18/)). WebPositive is WebKit inside Haiku with no extension system.

**Midori could not be pinned down.** Astian's product page describes a public, auditable browser and mentions needing extensions for ad blocking, but does not name the engine; third parties describe current builds as Electron and older builds as WebKitGTK. The engine cell is marked UNVERIFIED and the row is watch-only on the evidence available.

## 5. Independent engines

Nine rows. None of them offers a third-party page-driving API, and each is in a different stage of life.

- **Servo** is an engine rather than a browser: a Rust rendering engine with WebGL and WebGPU, adaptable to desktop, mobile and embedded use ([servo.org](https://servo.org/)). No extension system, no shipping consumer browser, and no journal-grade automation surface beyond `servoshell`.
- **Ladybird** has its own engine (LibWeb) and its own JavaScript engine (LibJS), and its alpha announcement says it "supports WebDriver for automated testing, as well as the Firefox DevTools protocol" ([ladybird.org/posts/alpha](https://ladybird.org/posts/alpha/)). That is automation of a Ladybird the driver launches. Extension support is reported by press in December 2026 as preliminary, with MV3 caveats, but the alpha post itself does not claim it; both are recorded, neither is relied on.
- **Flow**, Ekioh's TV and embedded browser engine, publishes nothing resembling an extension API or an automation protocol ([ekioh.com/flow](https://www.ekioh.com/flow/)).
- **Goanna** is Moonchild's Gecko fork behind Pale Moon and Basilisk. Their extension model is the pre-WebExtensions one: legacy XUL overlays with chrome privileges, which in principle can script the whole browser and in practice binds you to a format the rest of the ecosystem abandoned. Pale Moon's FAQ carries an entry asking whether it will support WebExtensions; the page as fetched resolved to a forum index rather than the answer text, so the exact wording of the "no" is unverified here even though the platform behaviour is not.
- **QtWebEngine** is the reverse case: Falkon and Konqueror are Chromium content with no `chrome.*` extension API, but Qt documents remote debugging through `--remote-debugging-port` or `QTWEBENGINE_REMOTE_DEBUGGING`, plus the `--remote-allow-origins` requirement for WebSocket clients ([Qt WebEngine features](https://doc.qt.io/qt-6/qtwebengine-features.html)). Konqueror has moved off KHTML onto QtWebEngine ([KDE apps](https://apps.kde.org/konqueror/)).
- **NetSurf** is its own engine with a long-standing minimal-JavaScript position; **Dillo** implements its own rendering engine and has no JavaScript at all ([dillo-browser.github.io](https://dillo-browser.github.io/)). Neither has an extension system.

## 6. Embedded runtimes

Six rows, all drivable only as processes we start.

- **WebView2** is Chromium content with no extension system. CDP is reachable by adding `--remote-debugging-port` through `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` or the `AdditionalBrowserArguments` registry policy ([Microsoft](https://learn.microsoft.com/en-us/microsoft-edge/webview2/how-to/debug-visual-studio-code), [Playwright's recipe](https://playwright.dev/docs/webview2)).
- **Android WebView** exposes CDP through `adb forward` to the app's WebView devtools socket, which the Chrome DevTools documentation covers directly ([remote debugging WebViews](https://developer.chrome.com/docs/devtools/remote-debugging/webviews/)).
- **WKWebView** has no CDP and no external driver. Inspection is available through Web Inspector; automation belongs to XCTest inside the app.
- **WebKitGTK** gives embedders WebKitWebDriver only when the app enables automation, and the driver spawns the app it controls.
- **Tauri** wraps whichever webview the platform provides, and its own docs are blunt about the gap: driving `tauri-driver` directly supports "only Windows and Linux ... as macOS has no WKWebView driver tool available", with macOS covered by CrabNebula's fork under a paid API key ([Tauri](https://v2.tauri.app/develop/tests/webdriver/)).
- **Neutralino** uses the OS webview and documents no automation surface.

## 7. Native messaging: where the host manifest goes

Only two families implement native messaging. Chrome-family browsers read a JSON host manifest registered per user or per system; Firefox reads the same JSON with a different allow-list key.

| Browser family | macOS | Linux | Windows | Allow-list key |
|---|---|---|---|---|
| Chrome | `~/Library/Application Support/Google/Chrome/NativeMessagingHosts/`; system-wide `/Library/Google/Chrome/NativeMessagingHosts/` | `~/.config/google-chrome/NativeMessagingHosts/`; system-wide `/etc/opt/chrome/native-messaging-hosts/` | `HKCU\Software\Google\Chrome\NativeMessagingHosts\<name>` | `allowed_origins` |
| Chromium | `~/Library/Application Support/Chromium/NativeMessagingHosts/`; `/Library/Application Support/Chromium/NativeMessagingHosts/` | `~/.config/chromium/NativeMessagingHosts/` | `HKCU\Software\Chromium\NativeMessagingHosts\<name>` | `allowed_origins` |
| Edge | `~/Library/Application Support/Microsoft Edge {Channel}/NativeMessagingHosts/`; `/Library/Microsoft/Edge/NativeMessagingHosts/` | `~/.config/microsoft-edge/NativeMessagingHosts`; system-wide `/etc/opt/edge/native-messaging-hosts` | `HKCU\Software\Microsoft\Edge\NativeMessagingHosts\<name>` | `allowed_origins` |
| Other Chromium forks (Brave, Vivaldi, Opera, Yandex, Whale, Ulaa, Arc, Dia) | `<user-data-dir>/NativeMessagingHosts/` — not vendor-documented for any of the eight | same convention, not vendor-documented | `HKCU\Software\<vendor>\NativeMessagingHosts\<name>` — not vendor-documented | `allowed_origins` |
| Firefox, and Gecko forks | `~/Library/Application Support/Mozilla/NativeMessagingHosts/<name>.json`; `/Library/Application Support/Mozilla/NativeMessagingHosts/` | `~/.mozilla/native-messaging-hosts/<name>.json`; `/usr/lib/mozilla/` and `/usr/lib64/mozilla/native-messaging-hosts/` | `HKCU\Software\Mozilla\NativeMessagingHosts\<name>` and `HKLM\SOFTWARE\Mozilla\...` | `allowed_extensions` |
| Safari | none — the extension messages native code in its containing app | none | none | n/a |

Sources: [Chrome native messaging](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging) (Chrome and Chromium paths, registry key), [Edge native messaging](https://learn.microsoft.com/en-us/microsoft-edge/extensions/developer-guide/native-messaging) (Edge paths, and the `Chromium` registry root), [MDN native manifests](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_manifests) (Firefox paths for all three platforms), [Apple](https://developer.apple.com/documentation/safariservices/safari-web-extensions) (Safari has no such API).

## 8. Disagreements between sources

| Point | Source A says | Source B says | What this research records |
|---|---|---|---|
| Opera and Manifest V3 | MDN's compat data records `manifest_version.v3` for Opera as not supported ([data](https://github.com/mdn/browser-compat-data/blob/main/webextensions/manifest/manifest_version.json)) | Opera still documents and ships Chrome-extension support and runs Chromium far past MV3's introduction ([dev.opera.com](https://dev.opera.com/extensions/)) | Contested. Both cited. Opera's MV3 status should be measured on a current build, not assumed from either page. |
| Orion and `chrome.debugger` | An App Store release note is reported to mention extension support for `chrome.debugger` and `chrome.tabGroups` ([App Store listing](https://apps.apple.com/us/app/orion-browser-by-kagi/id1484498200)) | Kagi's own API coverage data marks the `debugger` namespace `notreg` — namespace not registered — on both Orion macOS and iOS, with no evidence path, while other namespaces carry source references ([coverage](https://help.kagi.com/orion/browser-extensions/webext-api-coverage.html)) | The coverage page wins: it is generated from Orion's own implementation and dated evidence. Recorded as not supported, with the release note named. |
| Firefox and CDP | CDP was deprecated in Firefox 129, so "Firefox dropped CDP" is true from 129 onward as an opt-in ([fxdx.dev](https://fxdx.dev/cdp-retirement-in-firefox/)) | The removal landed later; Firefox 141 is the first version where CDP cannot be re-enabled, and Firefox 140 ESR retains it | Both are exact and both are cited. The version boundary is 141, with 140 ESR as the exception. |
| Safari and extensions under automation | Long-standing position: `safaridriver` starts a clean session, so installed extensions did not participate | Safari 26 release notes: "Added support for web extensions in WebDriver" ([notes](https://developer.apple.com/documentation/safari-release-notes/safari-26-release-notes)) | Both true, split by version. Anything written before Safari 26 is stale on this point. |
| DuckDuckGo's Windows engine | Early reviews described the Windows browser as running on WebView2 | DDG's own help page: the Windows browser moved from WebView2 to CEF to enable extension support ([DDG help](https://duckduckgo.com/duckduckgo-help-pages/passwords-autofill/adding-third-party-extensions)) | CEF is current. WebView2 is historical. |
| Ladybird and extensions | The alpha announcement describes WebDriver and the Firefox DevTools protocol, and says nothing about extensions ([ladybird.org](https://ladybird.org/posts/alpha/)) | Press in December 2026 reports preliminary extension support with MV3 caveats ([piunikaweb](https://piunikaweb.com/2026/12/17/ladybird-browser-finally-gets-support-extensions-theres-a-catch/)) | Both recorded. Neither is treated as a drive path. |
| Pale Moon and WebExtensions | The forum carries a long-standing thread titled "Will Pale Moon support WebExtensions?" | No positive vendor statement of WebExtensions support was found on the project pages read | Recorded as legacy XUL only, with the FAQ answer text unverified. |

## 9. What this means for Handcium

Fifty browsers and runtimes, four practical outcomes. The tiers below are the whole recommendation; nothing here is a plan.

### FULL DRIVE — 12 rows

Chrome, Chromium, Edge, Brave, Arc, Dia, Vivaldi, Opera, Opera GX, Yandex, Whale, Ulaa.

These are the only rows where a product can attach to the browser the user already owns. Each one needs, from us:

- an MV3 extension carrying the `debugger` permission, and host permissions wide enough for the pages it must reach;
- a user-visible install and a user-granted site-access step, because `debugger` is granted at install but site access is granted per-site in current builds;
- one debugger client per tab — a second attach, including an open DevTools window, is refused, so tab ownership has to be decided before attach;
- a bridge that survives MV3 worker teardown, which the debugger attachment itself provides while held;
- for the nine non-Chrome vendors, a per-vendor extension ID and store, because a Chrome Web Store ID does not exist in Opera's, Yandex's or Whale's store.

Dia is the only row in this tier with production evidence behind it today: the shipped extension is MV3 with `debugger` and a loopback bridge at `127.0.0.1:9777` ([manifest.json](../../extension/manifest.json)).

### FULL DRIVE, but only in a process we start — 6 rows

Electron, CEF, WebView2, Android WebView, Falkon, Konqueror.

No extensions anywhere in this tier. Control comes from a debugging port established at launch: `--remote-debugging-port` for Electron, CEF and Windows WebView2 (through `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS` or the registry policy), `adb forward` to the WebView devtools socket on Android, and `QTWEBENGINE_REMOTE_DEBUGGING` or the same port flag for QtWebEngine apps. Each needs a launch-time hook we do not control, a port we can discover, and — for WebSocket clients — a `--remote-allow-origins` value that admits us. The user's existing window is out of reach.

### LIMITED — 19 rows

Firefox, Firefox ESR, LibreWolf, Waterfox, Floorp, Zen, Mullvad Browser, Safari macOS, Safari iOS, Orion, SigmaOS, GNOME Web, Samsung Internet, DuckDuckGo, Tauri, WKWebView, WebKitGTK, Pale Moon, Basilisk.

Two different kinds of "limited" sit in this tier and they cost different things.

- **Content-script limited** (Firefox family, Safari on macOS and iOS, Orion, SigmaOS, GNOME Web, Samsung Internet): we can read and write the DOM in the user's own browser, and we cannot open a protocol session. No network interception, no `Page.navigate`, no response-body capture, no `Runtime.evaluate` in another frame without host permission. What this needs from us is a second action model built on DOM mutation and synthetic events, with its own correctness story, and — for Firefox — a native-messaging host with `allowed_extensions` as the only way to reach a local process.
- **Launched-session limited** (Firefox BiDi and Marionette, Safari `safaridriver`, GNOME Web's WebKitWebDriver, Tauri's `tauri-driver`): full DOM fidelity inside a browser we started, none of the user's state, cookies, logins or tabs. Each of these also demands a developer switch the user must throw: Allow Remote Automation plus `safaridriver --enable` for Safari, `remote.active-protocols` only up to Firefox 140 ESR, and on macOS a paid third-party driver for Tauri.

Samsung Internet and DuckDuckGo belong here for a third reason: their extension systems are deliberate subsets, approved by a store or restricted to one extension class, so the API surface we depend on may simply not exist.

### WATCH ONLY — 13 rows

Tor Browser, Chrome on iOS, Firefox on iOS, Edge on iOS, every other iOS browser, Midori, WebPositive, Servo, Ladybird, Flow, NetSurf, Dillo, Neutralino.

Nothing here accepts a page-driving client. Where anything is possible it is pixels, an accessibility tree, or user-level scripting — screen-scraping and synthetic clicks at the operating system, not the page. On iOS this is structural: the platform mandates WebKit, and only Safari exposes an extension point. Tor Browser is the same answer for a different reason: it is built so that extra code cannot be added without changing what it is.

### The one fact that cuts across all three tiers

There are exactly two browser families with a native-messaging channel, and they disagree on the manifest key (`allowed_origins` versus `allowed_extensions`) and on every path. Safari has no such channel at all. The extension in this repository does not use native messaging today: it holds host permissions for a loopback bridge on `127.0.0.1:9777` ([manifest.json](../../extension/manifest.json)). That choice is what makes one extension file portable across the twelve FULL DRIVE rows, and it is also why the LIMITED tier cannot borrow the same design unchanged — a content-script-limited browser needs a way to reach a local process that a loopback fetch from a page context may not survive.

### Rows and cells this research could not confirm

- Midori's current engine. Astian's page does not state it.
- Native-messaging host paths for Arc, Dia, Vivaldi, Opera, Opera GX, Yandex, Whale and Ulaa. Engine-inherited, not vendor-documented.
- Opera's Manifest V3 status. Two sources disagree, neither resolved here.
- Pale Moon's exact FAQ wording on WebExtensions. The FAQ URL resolved to a forum index.
- Ladybird's extension support. Press reports it, the alpha announcement does not.
- An unverified but repeated claim that recent Safari builds expose an MCP server through `safaridriver --mcp`. Nothing on Apple's developer documentation read for this brief mentions it, so it is excluded from the table rather than guessed at.
- Whether `chrome.debugger` works inside Edge for Android's Canary extension support. Kiwi's code is the lineage, but neither Microsoft nor the ports document the API subset.
