# Research evidence

| File | Question answered | Judged at source |
|---|---|---|
| `browsers/01-engine-matrix.md` | Which browsers and engines exist, what extension and page-driving APIs they expose, and what a driver can really do in each | PASS |
| `extension/02-cross-browser-apis.md` | What differs across Chromium, Gecko and WebKit extension packaging, APIs, native messaging, Safari and host-browser detection | PASS |
| `native/03-native-shell.md` | What Rust, Rune and the candidate desktop shells can reach on desktop and mobile | PASS |
| `perf/04-performance-budgets.md` | What the command latency ladder and proposed budgets are, and what “OpenSkydive” meant | PASS |
| `audit/05-current-extension.md` | What the shipped extension actually uses, where `chrome.debugger` is required, and what blocks Firefox and Safari | PASS |
| `gatepost/06-jayguard-to-gatepost.md` | What is done, pending, migrated, kept or delete-candidate in the jayguard-to-Gatepost move | PASS |
| `browsers/07-skydive-class.md` | What OpenAI Skydive and Freefall do, which techniques make them fast, and what that means for Handcium | PASS |
| `extension/08-store-policy-debugger.md` | Whether browser stores accept a `debugger` extension and what review and sideloading cost | PASS |
| `native/09-os-path-permissions.md` | What the OS path costs in permissions, prompts, signing and distribution | PASS |
| `native/10-macos-compute-options.md` | Which macOS compute options can measure the native path, at what price and minimum period | PASS |
| `native/11-narrow-permission.md` | Whether macOS 27.3 offers a narrow permission door for clicking and typing in another app | PASS |
| `browsers/12-access-path-catalog.md` | Every concrete access path per matrix row (extension+bridge, CDP direct, BiDi/Marionette, safaridriver, AppleScript, AX, adb, embedded flags), reach and friction each | PASS (one cosmetic flaw: mislabels two existing research files as missing; content unaffected) |
| `browsers/13-agy-at-home-read.md` | How agy-at-home attaches to Gemini web (CDP direct via agent-browser, port 9226, Chromium-only) and what transfers to Handcium's adapter | PASS (spot-checked clone `da07712`, bridge.py:76, :427) |
| `audit/14-agent-adapter-browser-assumptions.md` | Where browser assumptions are baked into the agent adapter (Dia wake, port 9777, chrome.debugger typing, copy) and the exact touch points a per-browser path must supply | PASS (spot-checked server.go:406, wire.go) |
| `browsers/15-best-effort-walls.md` | Best honest capability (READ/CLICK/TYPE/NONE) per WATCH-ONLY and launched-session row, switches and walls, safaridriver --mcp verified on-machine | PASS (spot-checked `safaridriver --help` grep mcp) |
