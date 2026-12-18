# Handcium architecture — first plan

Written 17 Dec 2026 from six judged research reports. This is the boilerplate plan Jay asked for:
research and plan, nothing built. Every claim here traces to a report in `docs/research/` and the reports carry
the sources.

## The finding that decides the shape

There are **three** ways to drive a browser, and they are not competitors — they are layers with different
reach and different speed.

| Path | Reach | Speed | Gives up |
|---|---|---|---|
| **CDP over loopback** (native, direct) | Chromium family only | 0.1651 ms measured round trip (vendor benchmark) | nothing on Chromium, everything elsewhere |
| **Extension** (native messaging) | 12 Chromium browsers full-drive; Firefox and Safari scripting-only | ~10 ms per hop on the message-passing path | Safari and Firefox lose `debugger` entirely — ~30 of ~50 commands |
| **OS level** (Accessibility + synthetic input) | every browser, every app, no porting | one command is 23 ms without a model; a model step is 1,678 ms | DOM detail, selectors, network and console |

The Skydive class proves the third path is real and ships: Freefall drives a browser with screen capture,
accessibility elements and synthetic input, and there is no CDP, no extension and no DOM anywhere in its tree
(`Capture.swift:37-41`, `Executor.swift:49-52`).

So Handcium is not "an extension plus ports". It is **one native core with three transports**, and the
extension is one of them.

## The layers

```
                       ┌──────────────────────────────┐
   agent sessions ────▶│  MCP server (one per session) │  exists today
                       └──────────────┬───────────────┘
                                      │
                       ┌──────────────▼───────────────┐
                       │  bridge  127.0.0.1:9777       │  exists today
                       └──────────────┬───────────────┘
                                      │
              ┌───────────────────────▼────────────────────────┐
              │        native core (Rust + Rune)               │  the new thing
              │  one command router, three transports          │
              └───┬──────────────┬───────────────────────┬─────┘
                  │              │                       │
        ┌─────────▼───┐  ┌───────▼────────┐   ┌──────────▼──────────┐
        │ CDP direct  │  │ extension      │   │ OS level            │
        │ loopback WS │  │ via native     │   │ AX + synthetic input│
        │             │  │ messaging      │   │                     │
        └─────────────┘  └───────┬────────┘   └─────────────────────┘
                                 │
                    ┌────────────▼─────────────┐
                    │ MV3 extension            │  2/3 built today
                    │  portable core (22 cmds) │
                    │  + CDP half (30 cmds)    │  Chromium only
                    └──────────────────────────┘
```

## What each browser actually gets

From the browser matrix: 50 browsers and runtimes sort into four outcomes.

| Tier | Count | Browsers | How Handcium reaches them |
|---|---|---|---|
| Full drive | 12 | Chrome, Chromium, Edge, Brave, Arc, Dia, Vivaldi, Opera, Opera GX, Yandex, Whale, Ulaa | extension with `debugger`, or CDP direct |
| Full drive, own process only | 6 | the ones we launch ourselves | WebDriver / WebKitWebDriver / tauri-driver |
| Limited | 19 | Firefox, LibreWolf, Samsung Internet, DuckDuckGo, Orion and others | content scripts and, where it exists, the OS path |
| Watch only | 13 | Tor Browser, and anything with no third-party API | OS path: pixels and accessibility |

The four tiers sum to 50 browsers and runtimes. Full breakdown in `docs/research/browsers/01-engine-matrix.md`.

Safari belongs to the second and third tiers at once: no `debugger`, scripting partial, signed App Extension
required — but the OS path reaches it perfectly, because OS-level input does not need the browser's permission.

## The numbers, and what they forbid

- **Sub-millisecond is real on exactly one path**: raw CDP over loopback, 0.1651 ms (vendor benchmark, not
  independently replicated). That is the floor.
- **The extension relay is ~10 ms.** Any command that goes through `runtime.sendMessage` cannot be
  sub-millisecond. This is the strongest argument for the native core speaking CDP itself.
- **A full DOM snapshot cannot be sub-millisecond** — serialising multi-megabyte DOM costs tens to hundreds of
  milliseconds. Neither can a screenshot.
- **A model step dominates everything**: 1,678 ms for a click that waits on a model, against 23 ms for a
  no-model command in Freefall.
- The budget table in `04-performance-budgets.md` stays a **proposal** until measured on a Mac.

## What the Skydive class teaches, concretely

1. **The action loop stops being a turn.** Frames stream continuously and commands execute line by line as they
   are written, so no step pays the sum of the others. Everything else is a constant-factor cut.
2. **Accessibility first, synthetic events second** — and there is a third mode worth stealing: Freefall's
   `background` mode posts events **to a specific PID without moving the real pointer**
   (`Executor.swift:49-52`). A cloud agent can therefore drive a browser Jay is using without hijacking his
   mouse. That is the difference between a tool he tolerates and one he keeps open.
3. **Capture cheaply**: 4 fps, 1280 px max edge, JPEG 0.7, luma-gated with a 1 s heartbeat
   (`Capture.swift:37-41`). Not a video pipeline — a change-driven one.
4. **A small local decider** for grammar and gating, so most commands never reach a model.

## The honest limits

- **iOS is a ceiling.** No third-party app can attach to Safari or another app's view; every inspection path
  needs a tethered Mac. The iOS app drives its own webview and nothing else, or iOS is out of scope.
- **macOS measurement is blocked.** The native path's frameworks exist only on macOS and this fleet has no
  macOS compute box (mini-arm is Linux aarch64, compute-mini Linux x86_64, five Devin VMs all Linux). Until
  Jay runs a harness or a Mac joins, no speed claim can be asserted.
- **`debugger` stays Chromium-only, forever.** No polyfill exists and none is coming.

## Order of work, once approved

1. Native core skeleton with the three transports stubbed behind one router — the interface is the expensive
   decision, not the implementations.
2. CDP-direct transport first: it is the only path that can prove the speed claim, and it needs no extension.
3. OS-level transport second: it is what makes "every browser" true without a port per browser.
4. Extension portability third, against `05-current-extension.md`'s ranked blockers.
5. iOS decision last, because it is a product call, not a technical one.

## Open gates

| Gate | Owner |
|---|---|
| Umbrella root name and the move | Jay |
| macOS measurement: his harness, a Mac box, or no speed claim | Jay |
| iOS in scope or carved out | Jay |
| The Gatepost delete list and re-enable | Jay |

## Where the evidence lives

The eleven reports are in `docs/research/`, grouped by their original folder names, with `docs/research/README.md`
as the index. Jay's Q22 A moved them there so a clone carries the evidence. `research/` remains ignored for
disposable working notes under the 3 Dec decision; `.gitignore` now says explicitly that `docs/research/` is the
tracked evidence.

Every report was judged PASS at source before the move. The report contents are historical evidence and were not
rewritten during the move.

### The macOS measurement options, now priced (C3, 17 Dec)

| Option | Cost | Verdict |
|---|---|---|
| Scaleway Mac mini M1-M, 8 GB, Paris | **€0.11/hr, 24 h minimum = €2.64 a day**, or €75/mo | cheapest workable rented; bare metal, VNC GUI, own tutorial for a CI runner |
| MacDuty M1, 8 GB | €7.99/day, €65/mo | simplest single-day option, no hourly billing |
| AWS mac2.metal | ~$15.60 minimum (24 h × $0.65, price secondary) | workable, worst minimum |
| **macOS VM on Jay's own Apple silicon Mac** | **€0** | **legal** — Apple's SLA permits "up to two (2) additional copies" for development and testing, quoted from apple.com/legal/sla. Blocked only by the fleet's no-Mac-compute rule, which is a decision, not a licence |
| GitHub-hosted macOS runners | free on public repos | **unusable**: a hosted runner has no logged-in GUI session, so `CGEvent` and ScreenCaptureKit cannot run. The free minutes look like an answer and are not one |

Every "synthetic events possible" cell is NOT CONFIRMED: whether TCC screen-recording consent and `CGEvent` work
on a given rented GUI session can only be settled by trying one real machine.

So the measurement question is not a money question. The free path exists and is legal; what stops it is a rule of
ours. That makes it a decision for Jay rather than a purchase.

## What the OS path costs in trust (C2, 17 Dec — headline confirmed independently)

**macOS 27.3 turned the Accessibility grant into the scariest prompt on the system.** It is now
**"System & App Protection Override"**, behind a red warning reading "your Mac will not be able to protect your
data from <app>". I confirmed this outside the child's report: TidBITS (2026-12-08), Daring Fireball and two
developer write-ups all describe the same rename and the same warning.

Three consequences that change the product, not just the plan:

1. **Denied, the failure is silent.** Synthetic events are dropped with no error to the caller — the system log
   says "Sender is prohibited from synthesizing events" while the API returns success. An agent that trusts a
   return code reports a click that never happened. Handcium must verify every write by reading it back, the way
   Freefall does (`Executor.swift`, `axType`/`replaceAll`).
2. **The Mac App Store is a dead end** — not a preference, a rule. The App Sandbox blocks `AXUIElement` access to
   other apps and all `CGEventPost*`, guideline 2.4.5(i) mandates the sandbox, and 2.5.1 is the clause Apple cites
   to reject apps that use Accessibility for automation. Distribution is Developer ID plus notarisation.
3. **Unsigned local builds lose their TCC grants on every rebuild**, so "just sideload it" is not a working story
   for Jay either.

**A lead worth chasing:** 27.3 split the old grant into the broad Override *and* a narrower new "Accessibility"
permission beside it. If the narrow one is enough to click and type, Handcium can ask for the small door and never
show the red warning. That is now a research question, not a guess.

## The store answer, and the sentence it fixes (C1, 17 Dec)

I had assumed the stores would frown on `debugger`. The opposite is true **inside Chromium**: MV3's remote-code
policy names the API as one of only two approved routes for remote logic, verbatim — "for such remote execution
are: **Debugger API**, **User Scripts API**" — so the CDP half of our extension is sanctioned architecture, not a
tolerated trick. The Chrome 155 enterprise restriction that would have narrowed it was announced 8 Sep 2026 and
rolled back: enforcement disabled by default from Chrome 158/159 and rolled back server-side for 155-158.

| Store | `debugger` | Risk |
|---|---|---|
| Chrome Web Store | allowed, and named as an approved route | **high — the pairing, not the permission** |
| Edge Add-ons | permitted; the word appears nowhere in its policy | medium, 7-day certification clock |
| Brave, Vivaldi | engine-inherited | lowest |
| Opera | probably, **UNVERIFIED** — no policy page exists | low policy, slow moderation |
| Firefox AMO | **no such API in Gecko** | blocked for this design |
| Safari | **no such API** | blocked for this design |

**The real risk is one combination:** `debugger` + `<all_urls>` + "drive any page" is the narrowest-permission
rule's worst case, and Chrome's review page singles out "dangerous permission requests" and broad hosts as reasons
a review runs long. Two live products ship that shape today, so it is judgement, not prohibition.

The design consequence: **do not ask for all URLs by default.** Ask per-site, grant on demand, and let the user
see the set. That is also the warmer product — the extension reaches exactly the tabs it was pointed at.

Firefox and Safari being blocked here is the same finding B5 and B2 reached from the code side, now confirmed from
the store side. It is the third independent confirmation that the extension cannot be the whole product.

## There is no small door on macOS (C4, 17 Dec — confirmed)

The hope was that 27.3's split gave us a narrow grant to ask for. It does not.

- The old Accessibility checkbox became **System & App Protection Override**. The new "Accessibility" list beside
  it is for **Apple-designated assistive technology only**, is empty by design, cannot be added to by hand, and
  Apple's own DTS tells other developers there is no procedure to join it (forums 857997).
- **Synthetic input was always its own TCC service**, `PostEvent`, merely *displayed* under Accessibility. Apple
  DTS: "There's actually a separate TCC service for this, `PostEvent`. … it's always been accounted for under
  Accessibility." I confirmed outside the report that `PostEvent` is now accounted for under the Override.
- So clicking and typing into another app requires the Override. The only narrower door is **scoping it**:
  `Choose Apps` with "Ask First" or "At Any Time" picks named apps. Vendor guidance is explicit that scoped mode
  trades reach — "black screen, blocking input and sending system keyboard shortcuts won't work".

**That trade is worth taking.** A scoped Override that touches only the browser Jay pointed at is a far better
product than a system-wide one, and it removes the worst of the red sheet even though the badge stays.

### The recommendation this leads to

Ship the OS path **where its trust cost is lowest first**. The red bypass sheet is a macOS-27.3 artefact; Windows
and Linux have their own models, and I have **not** researched them — do not spend a unit on that ordering until
one child has checked UIAccess/SendInput on Windows and the uinput/portal model on Linux. If those turn out cheap,
the universal path ships on desktop Linux and Windows before macOS, and macOS arrives last behind an explicit,
scoped, opt-in grant.

**Research complete.** Eleven reports — seven on the browser and platform question, four on the decisions they
raised — plus one sourced re-do. Every one judged at source. The remaining open items are decisions, not unknowns.
