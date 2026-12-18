# Handcium — boilerplate plan

Written 17 Dec 2026, on Jay's order: "Just boiler plate this thing. Just boiler plate research and plan,
nothing else." No code was written, nothing was built, nothing was moved.

## The target, in Jay's words

- One project, umbrellaed: Handcium Harness, Handcium Web Extension, Handcium Desktop.
- The extension recognises the browser it is installed in and adapts, so it is compatible with every browser
  we can name: Chromium family, Firefox, Safari, and the open-source browsers.
- Performance at native level, sub-millisecond where physically possible.
- A native app in Rust, with Rune, for desktop and mobile.
- AI models supported later. Not now.

## Research commissioned (six briefs, six children)

| Brief | Question it answers | Report |
|---|---|---|
| B1 | Which browsers exist, what engine, what extension system, what page-driving API, what native messaging — and can we drive it at all | `docs/research/browsers/01-engine-matrix.md` |
| B2 | The exact extension API and packaging deltas across Chromium, Gecko and WebKit, and how to detect the host browser | `docs/research/extension/02-cross-browser-apis.md` |
| B3 | Rust + Rune, the desktop shell choice, and the honest mobile ceiling | `docs/research/native/03-native-shell.md` |
| B4 | The latency ladder with real numbers, a command budget, and what "OpenSkydive" is | `docs/research/perf/04-performance-budgets.md` |
| B5 | What the extension we ship today actually uses, and what breaks on Firefox and Safari | `docs/research/audit/05-current-extension.md` |
| B6 | jayguard to Gatepost: done, pending, to migrate, to delete | `docs/research/gatepost/06-jayguard-to-gatepost.md` |

Briefs are the files beside this one. Every report is read-only research: no build, no browser launch, no edit.

## Phases after the reports land

**Phase 1 — adapter design.** Needs B1, B2 and B5. Output: the browser adapter interface, one adapter per
engine family, and the capability-tier list of which browser is full-drive, limited or watch-only. Design only.

**Phase 2 — extension portability.** Needs Phase 1. The work is whatever B5 ranks as the blockers; the
`debugger` API is expected to be the decisive one, since Safari has no equivalent.

**Phase 3 — desktop shell.** Needs B3 and B4. One picked shell, one picked scripting layer, one measured
command budget to hold it to. A spike, not a product.

**Phase 4 — mobile reality.** Needs B3. What is possible on iOS and Android with no desktop, written down as a
ceiling before anyone promises an app that reaches it.

**Deferred by instruction:** AI models, model routing, any agent surface. Not in this plan.

## Gates

| Gate | Why it needs Jay |
|---|---|
| Shape A or Shape B for the umbrella | a filesystem move, and possibly a root name only he can give |
| Any browser we cannot legally or technically reach (iOS Safari is the likely one) | accepting a ceiling is a product call |
| Committing these docs into the repo | they are untracked today; a lane branch is the clean home |

## What this costs

Research only: six read-only children on Mistral Vibe, no box, no build, no Mac compute. Nothing here has
touched the product, and the working tree still shows only the two untracked entries it started with.

## What the first three reports settle (17 Dec, judged against source)

- **"Compatible with every browser" cannot mean "the same abilities everywhere."** Deep page control is
  `chrome.debugger`: 7 non-comment call sites (`background.js:187,224,256,289,337,383,771`) feeding roughly 30
  of ~50 commands. Firefox and Safari have no equivalent, and no polyfill exists. I checked those seven lines myself.
- **The extension has two halves.** The CDP half is Chromium-only. The scripting half (~22 commands: every
  `dom_*`, tab and window lifecycle, ownership) uses standard APIs and is the portable core. Of 19 files, 13
  make no `chrome.*` call at all and five more mention it only in comments — verified by counting calls, not mentions.
- **iOS has a hard ceiling.** No third-party app can attach to Safari or another app's view; every inspection
  path (safaridriver, Appium, WebKit remote inspector) needs a tethered Mac and sees only your own content.
  Either iOS is carved out, or the iOS app drives its own webview and nothing else.
- **Sub-millisecond is real, but on one path only.** Raw CDP over loopback measured 0.1651 ms; the extension
  message-passing path is ~10 ms. So the fast route is the native app speaking CDP directly, not the extension
  relaying. This is the single most useful design fact in the research so far.

Budgets stay proposals until a box measures the rows marked ESTIMATE.

**OpenSkydive, settled by Jay 17 Dec:** "Neither, just the speed." The comparison is dropped; Handcium is held
to a measured budget instead.

## The reference class (Jay corrected the record, 17 Dec)

| What | Where | What it is |
|---|---|---|
| **Skydive** | openai.com/index/meet-skydive (14 Dec 2026) | ChatGPT's macOS app controls the computer by voice or typing; vendor claims 17x faster than earlier computer use on Default, 26x on Fastest; stop button, double-Escape, shortcut; Pro outside EEA/UK/CH and Business Premium |
| **Freefall** | github.com/walidboulanouar/freefall (MIT) | the leading open-source version: voice + screen agent for macOS, any model including local, no subscription, confirmation on sensitive actions, no telemetry |
| the clones | many, per B7 | people reimplementing it in days |

**Jay's goal, in his words:** "A lot of people just open source their version of Skydive. So that is what my goal is."

The architectural consequence, stated as a hypothesis until B7 reports: this class drives the computer at the
operating-system level — pixels, clicks and keystrokes — which needs **no browser extension at all**, and therefore
works on Safari and every Chromium fork identically. If that holds, Handcium is not "an extension, plus ports"; it
is a native OS-level agent with a deep extension path for the browsers where we can get one. That inverts the
current shape. B7 is asked to test it, not to assume it.

## The measurement blocker (found 17 Dec, measured)

The Skydive class drives a computer through macOS-only frameworks: Accessibility API, synthetic events
(`CGEvent`), screen capture (`ScreenCaptureKit`). None exists on Linux. So the OS-level path can only be built
and measured on macOS — and this fleet has no macOS compute box:

| Box | `uname -s -m` | Note |
|---|---|---|
| mini-arm | Linux aarch64 | `sw_vers: command not found` — it is Linux ARM, not a Mac mini |
| compute-mini | Linux x86_64 | |
| devin-6cf3ae3c (VM5) | Linux | five Devin VMs, all Linux |
| instabox / lightning-mint | no answer | instabox is locked until 2026-12-18T02:53:51Z |

The only macOS machine is Jay's Mac, which agents do not compute on. So one of three things must be true before
the native path can be promised at Skydive-class speed:

1. Jay runs a small harness himself and reports the numbers (his own typing and running is his, not an agent's).
2. A macOS box joins the fleet.
3. We build the OS-level path without a performance claim until one of the above is settled.

This is a gate, not a detail: "sub-millisecond" cannot be asserted from Linux.
