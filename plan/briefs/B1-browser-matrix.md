# B1 — Browser and engine compatibility matrix

MODE: research only. Read-only on this machine. You write exactly one file and touch nothing else.

## Why
Handcium drives a real browser through an extension plus a local bridge. Today it assumes Chromium.
Jay's order: "adaptively compatible with each and every browser ... such that it recognizes the browser
itself on the extension." Before any adapter is designed we need the honest matrix of what each browser
actually allows, so nobody plans a Safari path that Apple forbids.

## Answer for every browser you list, in one row
1. Engine and who ships it.
2. Extension system: WebExtensions? Manifest V2 / V3? proprietary (Safari App Extensions)? none at all?
3. The page-driving API it exposes: `chrome.debugger`-equivalent, raw CDP, WebDriver BiDi, `safaridriver`,
   adb/WebView, AppleScript, none.
4. Native messaging: supported? host-manifest path on macOS, Linux, Windows.
5. Mobile presence (own app, or a WebView skin).
6. Open source or not.
7. **What a page-driving product can really do there** — full drive, limited, or watch-only.

## Required coverage (add anything real you find)
- Chromium family: Chrome, Edge, Brave, Arc, Vivaldi, Opera, Opera GX, Chromium, Yandex, Samsung Internet,
  Ulaa, Naver Whale, DuckDuckGo browser, plus Electron and CEF applications.
- Gecko: Firefox, Firefox ESR, Tor Browser, LibreWolf, Waterfox, Floorp, Zen.
- WebKit: Safari macOS, Safari iOS, every iOS browser (Chrome, Firefox, Edge on iOS are WebKit),
  Orion, SigmaOS, GNOME Web/Epiphany, Midori, WebPositive (Haiku).
- Independent engines: Servo, Ladybird, Flow (Ekioh), Goanna (Pale Moon, Basilisk), NetSurf, Falkon
  (QtWebEngine), Konqueror, Dillo.
- Embedded: WebView2, WKWebView, WebKitGTK, Android WebView, Tauri, Neutralino.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/browsers/01-engine-matrix.md`

Layout: one big table (the 7 columns above), then a short section per engine family with the detail that
does not fit a cell, then a final section **"What this means for Handcium"** that sorts every browser into
three tiers — FULL DRIVE, LIMITED, WATCH ONLY — and names what each tier needs from us.

## Rules
- A URL for every row. No URL means the row is marked UNVERIFIED, not guessed.
- Where sources disagree, say both and cite both.
- No code, no recommendations beyond the three tiers, no plan.
- This is a research brief: do not implement, do not edit any product file.

## Stop
When the file is written, reply with a table: what you verified and where, the count of browsers covered,
and every claim you could not confirm.
