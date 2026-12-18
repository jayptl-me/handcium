# Every-browser adapter plan — Handcium harness (2026-12-18)

Status: draft for independent review. No code written. Research basis: four judged reports of
18 Dec — `docs/research/browsers/12-access-path-catalog.md`, `browsers/13-agy-at-home-read.md`,
`audit/14-agent-adapter-browser-assumptions.md`, `browsers/15-best-effort-walls.md` — on top of
the judged 50-row matrix `browsers/01-engine-matrix.md`.

## Goal, in one sentence

The Handcium harness (the `handcium agent` ACP half behind the HANDCIUM provider in T3 Code)
drives ChatGPT web, Gemini web, Claude web and Mistral web through any browser the user runs —
tiered honestly, from full driving of a running session down to documented walls.

Jay's picks this session: harness = the agent adapter; per-browser access paths (the bridge
stays for the browsers it serves); "every browser" = literally every matrix row. The 13
WATCH-ONLY rows have no full page-driving path — D6 gives documented best-effort OS control
where it exists (labelled READ / CLICK / TYPE / NONE per row) and explicit walls where it does
not; "impossible" is reserved for the specific capability that is impossible (every third-party
iOS browser row: NONE; Tor: unsupported by its own design). Nothing is sold as full that is not.

## Design: one seam, six drivers

The Go agent already talks to the browser only through `turn.Driver` / `turn.Tab`
(`handcium/turn/turn.go:131-152`) — the audit proves the logic is browser-agnostic and lists
the exact baked-in touch points (audit 14, §5). The plan keeps the seam and adds driver
implementations, selected by config instead of hard-wired to one:

| Driver | Browsers it serves | Mechanism | Tier reached |
|---|---|---|---|
| D1 tabdriver (exists) | 12 Chromium-family rows | MV3 extension + loopback bridge, chrome.debugger CDP | full, user's running session |
| D2 cdp-direct (new) | Chromium-family rows as **launched debug-port sessions**; Electron/CEF/WebView2/QtWebEngine/Android WebView (the FULL* runtimes) | launch or attach with `--remote-debugging-port`; Go CDP client; agy-at-home's pattern (port 9226 style, dedicated profile). Does NOT replace D1 for a user's already-running normal Chromium session — running-session reach stays D1's | full, launched session |
| D3 bidi (new) | Firefox family | WebDriver BiDi / Marionette, launched session | full, launched session |
| D4 safaridriver (new) | Safari macOS (+ GNOME Web via WebKitWebDriver later) | safaridriver launched session; probe `safaridriver --mcp` (verified on-machine 18 Dec) as an alternative transport. Safari web extensions are app-extension packaged with no debugger namespace and no native-messaging API; the AppleScript "Allow JavaScript from Apple Events" path is a separate, permission-gated running-session route | full, launched session; DOM-limited running session |
| D5 dom-scripts (new) | Firefox family, Safari — user's running session | content scripts / `browser.scripting` (Firefox; Safari Web Extension, packaged). Needs an explicit per-engine transport because Go cannot reach a content script directly: adapted loopback bridge where viable, a native-messaging host on Firefox (`allowed_extensions`), and no native-messaging channel exists on Safari (its running-session routes are the packaged extension and/or AppleScript JS behind a user setting). Also defines per-engine equivalents for `Tab.Eval`/page-context same-origin record `fetch` (content-script isolated world vs page world), input injection without CDP, and the model read/switch page JS — each marked supported or unsupported per site | limited, running session |
| D6 os-best-effort (new) | WATCH-ONLY rows (iOS set, Tor, tiny engines), Android browsers | macOS Accessibility + screencapture + AppleScript UI scripting; adb + uiautomator on Android; capability labelled READ / CLICK / TYPE / NONE per row (walls report 15) | best-effort, never sold as full |

Selection: `HANDCIUM_BROWSER=<id>` (browser-agnostic env via `internal/envcompat`), plus
auto-probe: extension worker present -> D1; debug port open -> D2; else the highest tier the
named browser supports. The bridge, token, tab-claim, window-lease and models-refresh layers
are untouched — D2, D3, D4 and D6 implement `turn.Driver` directly and never speak bridge
protocol; D5 is the exception and needs a per-engine transport (adapted loopback bridge or
native-messaging host), which is part of its build.

## Build order (phases, tests-first each)

1. **Neutralize.** Cover every Dia-named touch point in audit 14 §1 and §5: `wakeDia`
   (`internal/mcpserver/server.go:406-418`); manifest description (`extension/manifest.json:5`);
   bridge header and startup copy (`internal/bridge/bridge.go:2`, `:1381`); tabdriver comment
   and asleep copy (`handcium/tabdriver/tabdriver.go:1`, `:481`, `:512`); models cmd copy
   (`cmd/handcium/models.go:59`); setup/operator copy (`internal/setuptools/register.go:1178`,
   `:1184` and remaining Dia strings in that file); mcpserver capability and diagnostic wording
   (`internal/mcpserver/tools2.go:33-53` and the wider Dia wording in that file);
   `handcium/agent/prompt.go:53`, `:401`. The `DIA_*` env fallbacks
   (`internal/envcompat/envcompat.go:23-34`, `handcium/agent/agent.go:9`,
   `handcium/agent/state.go:456-458`, `handcium/sites/sites.go:134`) stay as backward-compat
   reads, listed here as kept-on-purpose. Behaviour unchanged on Dia/Ardia. Tests: existing
   suite green, plus a selector test with no extension present.
2. **D2 cdp-direct.** Go CDP client over the debug port; reuse the site adapters' page-JS via
   `Runtime.evaluate`; the Input calls (`handcium/tabdriver/tabdriver.go:281-294`) map 1:1.
   Proves the FULL* embedded tier and gives Chromium a no-extension launched-session path; it
   does not replace D1 for running sessions. Live probe: one ChatGPT turn and one Gemini turn
   through a launched Chrome debug-port session.
3. **D3 + D4.** Firefox BiDi and safaridriver launched-session drivers, sharing the CDP-command
   translation layer D2 forced us to write. Live probes: one turn per site per browser.
4. **D5 dom-scripts.** The biggest lift: the second action model for running Firefox/Safari
   sessions. Includes its own transport (adapted loopback bridge on Firefox; Safari's packaged
   Web Extension and/or the AppleScript-JS setting — no native messaging exists there), plus
   per-engine definitions for `Tab.Eval`/page-context record `fetch` (isolated-world vs page
   world), synthetic-event input, and the model read/switch page JS. Scope of phase 1:
   chatgpt and gemini only; **claude and mistral on Firefox/Safari running sessions are an
   explicitly deferred gap** until their record/REST flows have content-script equivalents —
   the provider labels those rows limited rather than silently missing them. Lands with an
   explicit "limited" label in the model list; per-site permission/banner handling (Gemini's
   `Allow once` flow, per agy-at-home read 13) comes with it.
5. **D6 best-effort + docs.** Per-row capability table surfaced in `handcium models` output;
   the WATCH-ONLY rows documented with their per-row READ/CLICK/TYPE/NONE label and the wall
   reason (report 15), never sold as full.

## Harness (test rig) impact

`handcium-harness/RUN-ON-VM.sh` gains a `BROWSER=` axis: one run per driver x one site smoke
plus one full four-site pass on the primary browser. The rig stays a separate thing from the
product (Jay's standing correction); it tests each tier, it is not a tier itself.

## Risks, stated

- Chrome shows a debugger-attached warning banner; one debugger client per tab — same today
  with D1, unchanged.
- Firefox ESR 140 is the last CDP-opt-in line; D3 uses BiDi, unaffected by the 141 removal.
- Tauri on macOS has a paid-driver wall (CrabNebula) — parked, documented, needs Jay's money
  gate if ever wanted (it conflicts with the free-only rule).
- D5's synthetic-event typing can break on site markup drift; the per-site page-JS is already
  isolated data (`handcium/sites/sites.go:15-32`), so drift fixes stay per-site. Its transport
  risk is real and named: loopback fetch from an extension worker is medium risk on Firefox and
  high on Safari, and Safari has no native-messaging channel — that is why D5 lands last and
  behind a review of its own.
- Store policy: all drivers sideload/dev-mode first; store submission is a later, separate gate
  (research 08).

## Out of scope

- No bridge redesign, no paid drivers or paid tiers, no iOS pursuit beyond the documented wall,
  no store submission. Landing and push of `dj/features` (102 commits ahead) remain separate.
