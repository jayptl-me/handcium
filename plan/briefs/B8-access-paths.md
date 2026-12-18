# B8 — Per-browser access-path catalog for the agent adapter (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: read-only research + one report file, no code changes.

Goal: For every row of `docs/research/browsers/01-engine-matrix.md` (50 rows, judged 17-18 Dec),
name every concrete access path the Handcium agent adapter (`handcium agent`, the ACP/T3 Code
half) could use to drive it, with limits and setup cost per path.

The paths to catalogue (add any you find):
- extension `chrome.debugger` -> bridge loopback (today's path; the 12 FULL rows)
- CDP direct: `--remote-debugging-port` / devtools socket attach to an already-running browser
  (which Chromium forks allow attach without relaunch? which force FULL* relaunch?)
- WebDriver BiDi / Marionette (Firefox family): attach to running profile or launched session only?
- safaridriver + AppleScript "Allow JavaScript from Apple Events" (Safari macOS)
- macOS Accessibility API incl. `AXManualAccessibility` on Chromium/WebKit apps, UI scripting,
  screencapture — the best-effort tier for undrivable rows
- adb forward + uiautomator/scrcpy (Android browsers, Android WebView)
- WebView2 / CEF / QtWebEngine / Electron / Tauri debug flags (the FULL* embedded tier)
- native messaging on Chromium vs Firefox (`allowed_origins` vs `allowed_extensions`)

For each browser row x path: can it reach (a) full page driving on the user's running session,
(b) full driving in a launched session, (c) DOM-only content scripts, (d) OS-level pixels/AX
only, or (e) nothing? One line each, cost and user-visible friction noted (relaunch, flags,
enable switches, paid drivers). Read the existing matrix and `extension/02-cross-browser-apis.md`
and `audit/05-current-extension.md` FIRST and build on them; do not re-prove what they judge.

Key question to answer beyond the matrix: is there ANY path to full driving of Firefox-family
and Safari users' own running sessions without launching a new one? Verify the "recent Safari
builds may expose safaridriver --mcp" claim from Apple documentation or dismiss it.

Output: `docs/research/browsers/12-access-path-catalog.md` (repo:
/Users/jay/Development/Projects/PersonalProjects/HandciumProject/handcium). Every claim carries a
URL or file:line. Budget: one working pass; end DONE even if partial, listing gaps.
Stop rule: stop when the report is written; if blocked, send STUCK to parent with the exact
error text, command and exit code, never a summary.
