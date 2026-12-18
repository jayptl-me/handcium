# B11 — Best-effort tier for the structurally undrivable browsers (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: read-only research + one report file, no code
changes.

Goal: Jay picked "literally every browser". Thirteen matrix rows are WATCH ONLY (every iOS
browser, Tor, Midori, Servo, Ladybird, NetSurf, Dillo, Neutralino, Flow, WebPositive) and the
Launched-session LIMITED rows need switches. For each such row, document the absolute best a
third-party agent can honestly do, with sources, so "every browser" ships as tiers with no
silent fakes:

- macOS: Accessibility tree reads (does AXManualAccessibility expose Chromium/WebKit content?),
  screencapture, AppleScript UI scripting clicks/typing (and its per-app permission gates),
  Shortcuts/Open Scripting Architecture — what can read a page's text, click a known button,
  type into a field, per row.
- Android: adb + uiautomator dump, scrcpy injection — read/click/type per browser row
  (Chrome, Samsung Internet, Firefox Android).
- iOS: confirm the wall — what iOS 17+ actually permits third parties (no AX tree access to
  Safari content? Screenshots? Shortcuts?) citing Apple documentation.
- Tor: confirm the design wall from the Tor Project's own docs.
- Verify or dismiss from Apple documentation the claimed `safaridriver --mcp` surface (the
  matrix excluded it as unverified).
- The launched-session LIMITED rows (Firefox BiDi/Marionette, GNOME Web WebKitWebDriver,
  Tauri driver): what exact user switches each needs, and which have a paid-driver wall (Tauri
  on macOS).

Deliverable shape: per row — best capability (READ / CLICK / TYPE / NONE), the switch or grant
it needs, the wall reason, sources. Output:
`docs/research/browsers/15-best-effort-walls.md` in repo
/Users/jay/Development/Projects/PersonalProjects/HandciumProject/handcium. Build on the judged
matrix (docs/research/browsers/01-engine-matrix.md); do not re-prove it. Budget: one working
pass; end DONE even if partial, listing gaps. Stop rule: stop when the report is written; if
blocked, send STUCK to parent with the exact error text, never a summary.
