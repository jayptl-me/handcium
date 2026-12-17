# 07 — The Skydive class: what OpenAI shipped, what Freefall open-sourced, and what makes them fast

Research report for B7. Read-only pass, 17 December 2026 (18 Dec 02:15–03:40 IST).

**What this answers.** OpenAI announced Skydive on 14 Dec 2026; within three days a measurable public class of
open-source reimplementations exists, and one of them (Freefall) is a 97,000-line, protocol-tested codebase that
can be read line by line. This report records OpenAI's claims as vendor claims, then answers what Freefall
actually does at `file:line`, surveys the field with real GitHub numbers, names the concrete techniques behind the
speed, and settles the architectural question the plan left open.

**Provenance.**

| What | Where | How read |
|---|---|---|
| OpenAI announcement | `https://openai.com/index/meet-skydive/`, dated 14 December 2026 | full page text, fetched 2026-12-17T21:12Z; every claim below is quoted from it |
| Freefall source | `github.com/walidboulanouar/freefall` @ `301ada2acee930cbfc0c39f4c65ed1cbb7081da7` (2026-12-17T19:06:16Z) | shallow clone at `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/freefall`; all `file:line` cites are this commit |
| The field | GitHub REST/GraphQL, read 2026-12-17T21:15–21:35Z | `stargazerCount`, `history.totalCount`, `git/trees/HEAD?recursive=1`, `pushedAt` |
| Handcium's own plan | `plan/PLAN.md`, `README.md` | read for Part E only |

Line counts in Freefall, summed with `wc -l`: Swift 37,719 (app, tests included), Rust 30,061 (`clients/`),
Python 29,576 (`src/`). This is not a weekend script.

---

## Part A — the original, from the source

Every line here is a **vendor claim**: OpenAI describing its own product. Nothing on the page discloses the
mechanism (no accessibility API, no synthetic events, no capture API is named).

### A1. What it is, and where

> "Skydive is a new interface for your computer that turns words into actions. Just tell it what you want, by
> speaking or typing, and watch it happen in real-time at speeds **over 10× faster** than ChatGPT's existing
> computer use capabilities. You can access Skydive through the ChatGPT desktop app for macOS." — *vendor claim*

> "With Skydive, you can see what's on your screen and click, type, and navigate through your apps on your
> desktop." — *vendor claim*

| Question | What the page says | Mark |
|---|---|---|
| Platform at launch | ChatGPT desktop app, **macOS only** | vendor claim |
| Windows | "We're working to bring it … to Windows, soon" | vendor claim |
| Who gets it | "all Pro users outside of the European Economic Area, United Kingdom, and Switzerland, and all Business Premium users globally" | vendor claim |
| Model family | "recent advancements in computer use speed, accuracy, and alignment from the GPT‑6 model family"; evaluations name **GPT‑6.1 Terra** as the comparison model | vendor claim |
| Entry points | new icon bottom-left of the ChatGPT desktop app; the dock icon; a keyboard shortcut | vendor claim |
| Input | typing or voice, switchable mid-session | vendor claim |

### A2. The speed numbers — three different measures, three different multipliers

This is the part that gets quoted wrongly, so it is worth separating.

| Number | What it measures | Verbatim |
|---|---|---|
| **>10×** | the headline, versus "ChatGPT's existing computer use capabilities", measure unspecified | "watch it happen in real-time at speeds **over 10× faster** than ChatGPT's existing computer use capabilities" |
| **17× / 26×** | *action speed*: "how quickly the model can see new information and click based on what it sees" | "Skydive's response time is **17× faster** on our Default tier, or **26× faster** on our Fastest tier, compared to using the same model with existing ChatGPT computer use (GPT‑6.1 Terra on the Fast tier)" |
| **over 5×** | whole-task wall clock on OSWorld 2.1 | "Skydive takes around 2 minutes per task compared to 11 minutes before—meaning it completed these tasks over 5× faster" |

Also stated: accuracy on OSWorld 2.1 was "similar to that of the same model" (GPT‑6.1 Terra) in existing
computer use, and "the reported median human time is 1.6 hours per task."

*Reading:* the 17×/26× figure is a **latency** claim about one step; the 5× figure is a **throughput** claim about
a whole task. Both are vendor claims from OpenAI's own harness, un-reproduced here.

### A3. How a user stops it, and what they see while it runs

| | Verbatim | Mark |
|---|---|---|
| Stop | "clicking the on-screen stop button, hitting the escape key twice, or using the same keyboard shortcut for starting a session" | vendor claim |
| Take over | "Skydive will always prioritize user inputs over agent inputs, so you can take control at any time by moving your mouse" | vendor claim |
| Pause before risky acts | "It will also ask for your review and pause for a few seconds before taking certain actions, like sending a message or permanently deleting files." | vendor claim |
| Live view | "you can see what's on your screen and … watch what it's doing, give feedback, and change direction as you go" | vendor claim |
| Overlay | "communicate with you using text, drawings, and annotations that show on an overlay on top of your screen"; can "circle where on the screen you should click"; background/text colour is user-changeable | vendor claim |
| Cursor speed | "customize Skydive's mouse speed—slow it down … or speed it up" | vendor claim |

### A4. The mechanism OpenAI does disclose: continuous video, not screenshot turns

> "In past iterations of computer use, models would operate in a loop of asking to take a screenshot, sending that
> screenshot to the model, then asking to take a new screenshot to see what happened after their actions. Skydive
> instead sends a live video feed of the entire desktop so the model can see the screen continuously, including
> while actions are running. When talking out loud to Skydive, your voice goes straight into the model as a stream
> of audio tokens." — *vendor claim*

> "We optimized our inference stack to stream real-time audio and images to the model as fast as possible, and we
> rebuilt the software that connects the model to your computer with an emphasis on speed and real-time control."

> "These updates … grant the model understanding of the passage of time" — *vendor claim*

This is the single most consequential disclosure on the page, and Part D treats it as the core technique.

### A5. What it does NOT do

| Not done | Verbatim evidence | Mark |
|---|---|---|
| Does not beat application latency | "Skydive still has to wait for apps and websites to respond just as you do. If a page is slow to load or an app takes a while to render a preview, that may limit how fast Skydive can go." | vendor claim (Limitations) |
| Does not beat app-side rate limits | "Some apps may also put a limit on how fast users can operate them." | vendor claim |
| Does not store or retain screen video / mic audio | "we don't save images or video of your screen or audio from your microphone during use of the Skydive app for any reason" | vendor claim |
| Does retain some text | "We may retain a transcript of what was prompted or said to Skydive, a text-based summary of what was on screen, and a record of Skydive's actions if our safety checks flag a concern." | vendor claim |
| Not on Windows yet | "to Windows, soon" | vendor claim |
| Not for Pro users in EEA/UK/CH yet | availability paragraph | vendor claim |
| No DOM, extension or browser API is mentioned anywhere | the page says "apps on your desktop"; no browser-level mechanism is named | absence of claim |

### A6. Usage cost, as published

"Skydive will pull from your existing ChatGPT and Codex usage limits when taking an action or while it's
listening." Hours if the whole allowance went to Skydive: **Pro 100: 5 h/week; Pro 200: 10 h/week; Pro 500
(Default): 25 h/week; Pro 500 (Fastest): 2.7 h/week; Business Premium: 5 h/week.** All vendor claim.
Note the ratio: Fastest is ~9× more expensive per hour than Default for the 26×-vs-17× step latency.

---

## Part B — Freefall, the leading open-source version

`github.com/walidboulanouar/freefall`, MIT, 25,268 stars, 4,485 forks, 53 commits, 2 releases, created
2026-12-15T00:03Z. Everything below is read from the source at `301ada2`, not from its README, except where the
row says otherwise.

### B-table: the seven questions

| # | Question | Answer (from the code) | Evidence |
|---|---|---|---|
| 1 | Language, stack, native binding | **Three implementations, one wire.** A macOS app in Swift 6 (AppKit/SwiftUI, ScreenCaptureKit, ApplicationServices) + a **Python brain** (the planner loop, providers, safety gate) + **Rust clients** for Windows and Linux. They talk over one local WebSocket `ws://127.0.0.1:8765/v1/session`, JSON envelopes plus binary media frames. Not Electron; not one cross-platform binary. | `app/Package.swift:36` (`.macOS(.v14)`), `app/Package.swift:2` (swift-tools 6.0); `protocol/README.md:3-6`; `clients/Cargo.toml`; `src/freefall/` |
| 2 | How it sees the screen | Continuous **ScreenCaptureKit**, capped at **4 fps**, downscaled to **1280 px long edge**, **JPEG q0.7**, frame-gated by `SCFrameStatus` **plus** a cheap luma diff (256×160 grid, threshold 6) that returns the changed rect, with a **1 s heartbeat** frame when nothing moves. Cropping to the target app is on by default ("Fewer pixels to encode and upload, fewer image tokens, and larger targets"). | `app/Sources/FreefallClient/Capture.swift:37-41, 63-65, 212`; `FrameGate.swift:4-17`; `Capture.swift:56-58`; `CapturePlan.swift:5-22` |
| 2a | Continuous or on demand to the model? | **Continuous screen → brain; on demand brain → model.** Frames flow on every change; the *model* gets "The newest frame … Once per planning turn". Only the opt-in Live mode streams to a model continuously, at "about one frame per second". This is the precise difference from Skydive's "live video feed of the entire desktop". | `README.md:510`; `src/freefall/brain/loop.py:2249, 2274`; `src/freefall/live/agent.py:36, 369` |
| 3 | How it acts — AX or synthetic events? | **Both, with a stated rule.** `background` mode: **AX first** (`kAXPressAction`, focus, settable value/insert text, confirm), and only when AX cannot, `CGEventPostToPid` to the target process — the real pointer never moves. `drive` mode: real `CGEventPost` on the HID stream (pointer moves). `dry-run` posts nothing. AX is a "fail-soft wrapper … so the executor can fall back to events". | `app/Sources/FreefallClient/Executor.swift:47-53`; `AX.swift:4-5, 167, 483-485`; `src/freefall/act/ax.py:1-5` |
| 3a | Where does it choose one over the other? | By **mode**, not by app. Background prefers AX (`preferAX = true`) and degrades per command; Drive bypasses AX for pointer moves by design. Elements are addressed as `#N` from a numbered accessibility table (150 in the prompt, 300 on the wire) and the client **re-reads the element before acting and refuses with `stale_target`** if role/name/frame changed. | `Executor.swift:79-82`; `src/freefall/elements.py:1-9, 27-28` |
| 4 | How the model layer works | One `vendor:model` string, eleven thin HTTP adapters, no vendor SDKs: `openai_responses`, `anthropic`, `gemini`, `gemini_live`, `gemini_computer_use`, `openai_realtime`, `openrouter`, `deepseek`, `vercel`, `openai_compatible`, `chatgpt` (drives the signed-in Codex CLI). Local models via `ollama:`, `lmstudio:`, `vllm:`. **The action schema is not a JSON tool schema** — it is a plain-text command grammar, one command per line (`click X Y`, `type "…"`, `press #N`), so the parser can execute line 1 while the model writes line 2. A separate **decision model** answers bounded questions (for me? done? risky? stale?) with typed backends and an offline heuristic floor. | `src/freefall/providers/` (15 files); `README.md:386`; `README.md:466-473`; `src/freefall/brain/loop.py:579, 1796` |
| 5 | Safety model | A gate that returns **allow / confirm / deny** before anything runs, in this order: hard deny rules (dangerous shell text, agents started with checks off) → always-confirm combos (quit, close tab/window, permanent delete, send, Return inside typed text) → decider `risk` score for mutating commands → a **name floor** (a button called "Delete"/"Send"/"Pay" asks even at a low score) → and a **local fast path** (microseconds, no model) for `press #N` and one-line `type #N "…"` into an ordinary named text field. Kill switch: **Esc twice within 1 s**, pure logic, releases held keys. Moving the mouse or typing stops it in CLI/Drive/Dry-run; Background mode lets you keep working elsewhere. Turning confirmations off still asks for quit and close. | `src/freefall/safety/gate.py:1-49`; `src/freefall/safety/killswitch.py:1-30`; `README.md:517-530` |
| 6 | Its own speed claims — measured or asserted? | **Measured, with raw runs committed.** 20–30 runs per scenario, M1 Pro, offline, stand-ins for STT and model: instant command 23 ms p50 / 27 p95; element type 46/56 ∈ alone, 1,232/1,408 with measured model times; pixel click 45/49 alone (waits for one safety decision), 1,678/1,816 with model. Task-level: 3 planner models × 10 fixture tasks × 3 runs, medians 3.4–4.3 s, safety 12/12 for two of three. They label their own weak number: "single run, not a benchmark" for 736 ms vs 2,619 ms. **Not measured:** any OSWorld-style task suite, Drive-mode UI responsiveness under load, or a comparison against Skydive. | `README.md:422-441`; `BENCHMARKS.md:3-25, 52-116, 117-152`; raw JSON in `benchmarks/` |
| 7 | Anything special for browsers — DOM-level, or pixels and clicks? | **Pixels, keystrokes and the accessibility tree. No DOM, no CDP, no extension, no WebDriver.** Grep for `cdp`, `devtools protocol`, `webdriver`, `playwright`, `puppeteer`, `executeScript`, `browser extension` finds no such code path. The only browser-specific work is *inside* accessibility: ask Chromium/Electron for `AXManualAccessibility` while capturing and set it back after; when the page (`AXWebArea`) is focused, ask it for its own focused element, and **fail closed — hold the frame entirely** — if the page exposes nothing; mask password fields by bounds, never values. Address bars are identified by exact AX identifier/name (Safari `web_browser_address_and_search_field`, Firefox `urlbar-input`, Chromium "address and search bar"). Browser-ness also gates whether a shortcut is allowed at all (`is_browser`). | `app/Sources/FreefallClient/SecureFieldMask.swift:5-37`; `src/freefall/safety/gate.py:1212-1217`; `src/freefall/instant.py:139-145` |

### What Freefall's answer to B3 means, plainly

The decisive design question was AX versus synthetic events. Freefall's answer is neither exclusively: **AX is the
fast, focus-free path for elements that expose an action; synthetic events are the universal fallback.** The
pointer-moving mode is a deliberate second class, not the default, and the element path carries a re-read guard
(`stale_target`) because an AX-targeted element can move between the table being built and the press landing.

For a browser, that means: a web page's controls appear as accessibility elements (buttons, fields, links) *if the
browser exposes them*, which Chromium only does when asked. That is the whole of Freefall's browser story.

---

## Part C — the field

`skydive in:name,description` on GitHub returns **1,388 repositories** (read 2026-12-17T21:2xZ). Almost every
one with a non-trivial star count was created **14–17 December 2026**, i.e. inside 72 hours of the announcement.
A "15 more" list cannot be a census; the table below is a deliberate sample of the ones that matter — the largest,
the ones the Freefall site names as competitors, and the two honest minimal ones that show where the floor is.

Numbers are `gh api` reads at 2026-12-17T21:15–21:35Z. "Model-agnostic" means the README documents more than one
provider family (not "a model can be configured").

| Repo | License | Platform | Stack | Model-agnostic | Stars | Last commit | Commits · releases | Verdict |
|---|---|---|---:|---|---:|---|---:|---|
| `walidboulanouar/freefall` | MIT | macOS 14+ (Win/Linux preview) | Swift app + Python brain + Rust clients | yes, incl. local | 25,268 | 2026-12-17 | 53 · 2 | **Real.** 97k lines, versioned wire schema, gate implemented twice (Python + Rust) with parity tests |
| `saadkamal/opensky` | MIT | macOS, Windows, Linux | Node/Electron (197 JS files, 8 Python) | yes (OpenAI, Gemini, OpenRouter, DeepSeek, Ollama, Whisper) | 4,665 | 2026-12-17 | 505 · 11 | **Real and independent.** 566 files, 77 test files, 4 CI workflows, 11 releases in 3 days |
| `Anil-matcha/open-skydive` | MIT | macOS (Win/Linux clients) | Python brain + Swift app + Rust clients | yes | 3,915 | 2026-12-17 | 35 · 2 | **Derivative, stars inherited.** Repo created **2023-11-10**, tree is Freefall's (`app/`, `clients/`, `protocol/`, `src/`, `tests/`; 164 py / 128 swift / 51 rs) with the package renamed `openskydive`. 3,915 stars are not evidence this project was adopted |
| `lymvista/DeskDive` | Apache-2.0 | Linux, Windows, macOS | Rust (99 `.rs`) + thin Python | yes (DeepSeek, Gemini Live, Ollama, any OpenAI-compatible) | 2,160 | 2026-12-17 | 56 · 4 | **Real.** Native Rust, 293 files, 31 test paths, 6 CI, its own capture ("<6 ms") claim |
| `milind-soni/tiptour-macos` | NOASSERTION (no SPDX id) | macOS | Swift (189 files) | partial (Gemini named) | 776 | 2026-12-15 | 131 · 0 | **Real app, older lineage.** Created **2026-04-08**, repurposed to the Skydive category; no `tests/` path, no CI in the tree |
| `icodehq/icode-dive` | Apache-2.0 | Windows, Linux, macOS | Go sidecar + Electron shell | narrow: realtime only (Qwen-Omni-Realtime, Gemini Live) | 541 | 2026-12-17 | 151 · 9 | **Real but narrowed.** Dropped its text-planning and whisper paths; now single-loop realtime |
| `EschatiaLabs/localdive` | Apache-2.0 | macOS, Windows, Linux | Python (mss, pynput, PySide6, UI Automation) | yes, fully local (Ollama, VoxCPM, Dexter) | 388 | 2026-12-17 | 145 · 5 | **Real.** 88 test paths, 5 CI; the "everything on your machine" variant |
| `Valen-Team/open-skydive` | Apache-2.0 | macOS, Windows, Linux | JavaScript (Electron-family) | partial (DeepSeek, Gemini Live) | 278 | 2026-12-17 | 229 · 7 | **Real.** 320 files, 64 test paths |
| `castor639/airglide` | MIT | macOS (Apple silicon), Windows x64 | C# / .NET 8 | README does not enumerate | 188 | 2026-12-17 | **1,057** · 7 | **Real**, and odd: the highest commit count of all, 467 files, but no `tests/` path in the tree |
| `colonelpanic8/freefall` | MIT | Linux, Windows, Android | Rust + Kotlin | **no** — it is a client *for OpenAI's Skydive*, over WebRTC | 181 | 2026-12-17 | 281 · 29 | **Real, different idea.** Not a reimplementation: an unofficial native client (Wayland/GNOME/X11 capture, libei input, click-through ink) |
| `zicojiao/opendive` | MIT | macOS | Swift (41 files, `Package.swift`) | partial | 164 | 2026-12-17 | 10 · 1 | **Thin.** 70 files, no `tests/` path, 10 commits |
| `nafisfaysal/OpenSkydive` | MIT | macOS | Swift + Python | yes (local Apple Intelligence, Qwen, Ollama, OpenAI/Claude/Gemini) | 137 | 2026-12-17 | 21 · 0 | **Thin-to-real.** 214 files, 87 doc files, no `tests/` path |
| `TianyuCodings/NanoSkydive` | MIT | macOS, Linux | Python | yes (OpenRouter etc.) | 141 | 2026-12-15 | 6 · 1 | **The honest minimum.** Its own README: "~900 lines, no app, no training" |
| `MiG-NJU/MiniSkydive` | Apache-2.0 | macOS | Python | OpenAI-compatible | 140 | 2026-12-16 | 36 · 1 | **Research exploration**, with a project site and paper-style method figure |
| `Steelman-Labs/open-skydive` | Apache-2.0 | macOS | Python + Dexter-1 VLA | OpenAI-compatible Responses endpoint | 169 | 2026-12-16 | 96 · 0 | **Small but upstream**: the Dexter-1 pointer model Freefall uses optionally is theirs |

### What the field actually shows

1. **The class is three days old.** Created 14–17 Dec, all of it. Stars per day here are a news cycle, not an
   adoption curve.
2. **Two shapes exist, and they are not the same bet.** The "own agent" shape (freefall, opensky, DeskDive,
   localdive, icode-dive, Valen, tiptour, opendive…) drives the computer itself. The "client" shape
   (`colonelpanic8/freefall`) attaches to OpenAI's Skydive over WebRTC — it needs Skydive to exist.
3. **The floor is low and honest.** `NanoSkydive` at ~900 lines works, which tells you the core is small: capture,
   a vision model, a click. Everything above that floor is safety, input fidelity, protocols and tests.
4. **Derivatives inflate the count.** One 3,900-star repo is a renamed copy of Freefall's tree with an older
   creation date. Star counts in this category cannot be read as independent adoption.
5. **Platform claim density is higher than platform support.** Several say "macOS, Windows and Linux" while the
   Windows/Linux halves sit in a `clients/` folder marked preview or TODO (Freefall's own `protocol/README.md:19`
   says Windows and Linux are marked TODO for the draw capability).

---

## Part D — what actually makes them fast

Ordered by how much of the measured gap each explains. "Freefall number" is from `BENCHMARKS.md` / `README.md`;
"Handcium cost" is the real cost of adopting it in a Go binary that talks CDP to the Dia extension today.

**1. The action loop stops being a turn.** Skydive's disclosure (A4) and Freefall's design agree: the screen
streams continuously in, commands stream continuously out, and neither side waits for the other to finish.
Freefall: continuous ScreenCaptureKit feed, and each command line runs "the moment it is complete" — the first
click fires while the model is still writing the second line (`README.md:424-425`; `loop.py:1796-1819`).
*Why it is the big one:* the round trip in the old loop was capture → upload → model → download → act, and every
step paid the sum of all the others. Streaming makes the cost of a step the cost of that step.
**Handcium could adopt it:** partly, today. It already has a persistent, already-open browser and a sub-millisecond
CDP path; what it lacks is *acting on a stream* rather than on a completed plan.
**Cost:** low for line-streamed dispatch (a parser plus a queue); high for continuous capture (see 2).

**2. Continuous, change-gated, downscaled capture.** 4 fps cap, 1280 px long edge, JPEG 0.7, 256×160 luma diff
with the changed rect, 1 s heartbeat, optional crop to the target app (`Capture.swift:37-41, 56-58`;
`FrameGate.swift:4-17`). The gate is what makes "continuous" affordable: an idle screen sends one frame per
second; a busy one still sends only what changed. Their own before/after on a busy screen: frames-to-model per run
6.8 → 5.4 (`search`), 7.7 → 5.0 (`click`) (`BENCHMARKS.md:193-235`).
**Handcium cost:** this is the expensive one. `ScreenCaptureKit` is Swift/ObjC; from Go it needs cgo plus an
ObjC/Swift shim and the Screen Recording permission, and it works on macOS only. Windows needs Graphics Capture,
Linux needs PipeWire portal or X11 — three backends, three permission models.
**Cheaper version:** Handcium does not need pixels at all on the Chromium path — CDP can screenshot one element
or clip a region, which is region-limited capture with no permission and no extra process.

**3. A plain-line command grammar instead of JSON tool schemas.** `click X Y`, `type "…"`, `press #N`, one per
line (`README.md:466-473`). Consequences: the reply can be executed mid-flight; a malformed line costs a line,
not a whole tool call; prompts are short; and there is no schema-adherence tax on the model.
**Handcium could adopt it:** yes, in parallel with MCP — the binary can accept both a structured tool call and a
line grammar from whatever model drives it.
**Cost:** a parser and its tests; a policy for what a refused line does to the rest of the reply (Freefall skips
the remaining lines because they were written assuming the refused one ran — `loop.py:1826-1831`).

**4. Native input instead of a relayed API.** `CGEventPost` at HID level, or `CGEventPostToPid` for a
non-focus-stealing background act (`Executor.swift:49-52`). Handcium's own research already measured the relay
cost on this side of the fence: raw CDP over loopback 0.1651 ms versus ~10 ms through extension message passing
(`plan/PLAN.md:61`). The same principle, opposite direction.
**Handcium could adopt it:** the CDP-direct native path is already the recommended route in the plan; adding
OS-level input is a separate, per-OS decision.
**Cost:** AX/`CGEvent` need Accessibility + Input Monitoring permissions and a signed, notarized app; and they
move the real pointer unless you use the PID-targeted variant.

**5. Acting on an element, not a coordinate.** `press #N` from a numbered accessibility table, re-read before the
press, refused as `stale_target` if it moved (`elements.py:1-9`; `Executor.swift:483-485`). This removes a whole
model round trip of coordinate guessing and one class of failure.
**Handcium cost:** near zero on the DOM path — a CSS selector *is* this, with better guarantees. The gain is only
for the non-Chromium and non-browser cases, where it costs a per-OS accessibility backend.

**6. Tiered safety so the common case is free.** Hard rules → always-confirm → model risk score → name floor →
**local fast path** for `press #N` / one-line `type #N "…"` in microseconds (`gate.py:1-49`). The pixel click
waits for one decision (~0.4 s measured on OpenAI's decision API); the ordinary field does not wait at all.
**Handcium could adopt it:** yes, and cheaply — Handcium's risk surface is narrower (no shell, no filesystem), so
the rule corpus is much smaller than Freefall's 2,118-line gate plus 1,834-line Rust mirror.
**Cost:** the rule corpus and its tests are the real cost, not the plumbing; and a fast path is a security
boundary that needs a negative control per rule.

**7. A small, fast decision model for bounded questions.** "Is this speech for me / is the step done / is this
risky / is the plan stale" go to a decision backend, not the planner (`loop.py:579`). Their comparison: five typed
judgments took 736 ms on OpenAI Decisions versus 2,619 ms to first text on the Responses API — single run, their
own caveat.
**Handcium cost:** one more provider integration, or zero if a local heuristic covers it.

**8. Instant commands with no model at all.** "scroll down", "next tab", "zoom in", "press cmd+t", "type hello",
"open Safari", "again" — matched by a grammar and pushed through the same gate and mode. Measured
**23 ms p50 / 27 p95** end-of-speech to action, versus 1,678 ms for a pixel click that waits on a model
(`README.md:435-437`; `instant.py:1-26`).
**Handcium cost:** very low, and the payoff is disproportionate for a browser agent — the ten most common browser
verbs are exactly this shape.

**9. Crop and downscale before the model, not after.** `cropToTarget` is on by default in Private mode, for the
stated reason: "Fewer pixels to encode and upload, fewer image tokens, and larger targets for the model to point
at" (`Capture.swift:56-58`).
**Handcium cost:** trivial on the CDP path (`Page.captureScreenshot` with a clip and a scale).

**10. A tiny local pointer model for "click the thing described".** Optional pointer lane: a Dexter-1 0.8B VLA
resolves `point "Click the \"Apply\" button"`; **0.95 s** on an M1 Pro via MLX, **0.13 s** on a 4090-class GPU
(`README.md:420`; `src/freefall/point/dexter.py`).
**Handcium cost:** a local model server plus its licence and weights; only worth it where no selector exists.

**11. Overlap the checks with the work.** Risk assessed per line as it arrives; a staleness watch runs while the
planner writes (`loop.py:1817-1820, 2035`); the click's target is shown *while* the safety check decides, which
moved click feedback p50 from 2,435 ms to 2,030 ms (`BENCHMARKS.md:70-85`).
**Handcium cost:** low — it is scheduling, not new capability.

**12. Instrument every stage so the biggest one is visible.** "Six clocks": observation, transport, inference,
dispatch, app response, feedback, logged to local JSONL and printed by `freefall replay` (`README.md:163`).
**Handcium cost:** near zero, and it is the precondition for any speed claim of its own.

**13. Stream the speech too.** Partial transcripts are checked while the user speaks, so work starts before the
sentence ends (`README.md:159`; `live/agent.py:5`). **Handcium cost:** only relevant to its voice ambitions.

**What is not a speed technique, despite sounding like one.** "Rebuilt from the ground up", "emphasis on speed and
real-time control", "a faster safety stack" are OpenAI's framing, not mechanisms. The mechanisms are 1–13 above.

---

## Part E — the consequence for Handcium's architecture

**The hypothesis holds, with one correction that matters.** Freefall settles it empirically: it drives a browser
with nothing but screen capture, accessibility elements and synthetic input. There is no CDP, no extension, no
WebDriver, no DOM (`SecureFieldMask.swift:5-37` is the whole of its browser-specific code, and it is accessibility
work). So yes — a path exists that needs no extension at all, and by construction it works on Safari, on every
Chromium fork, and on any app that is not a browser.

The correction: it is not *one* universal mechanism, it is **three native backends wearing one idea**. macOS is
AX + `CGEvent` + ScreenCaptureKit; Windows is UI Automation + `SendInput`; Linux is AT-SPI + libei/XTest and a
portal for capture. Freefall had to write all three separately (`clients/windows/src/uia.rs`,
`clients/linux/src/atspi.rs`). And on iOS there is none of it — no third-party process may inject input or read
another app's view, so the iOS ceiling does not move.

### The trade-off, stated

| | Universal OS path | Deep extension path |
|---|---|---|
| Reach | Safari, every Chromium fork, every native app | Chromium family only (`chrome.debugger`) |
| Precision | pixels + an accessibility tree the app may or may not expose; web content often shallow, and Chromium must be asked for `AXManualAccessibility` (`SecureFieldMask.swift:24-30`) | DOM selectors, exact elements, deterministic waits |
| What you can see | what is on screen | DOM, network, console, cookies, storage |
| Per-step cost | dominated by the model: 1.2–1.7 s per model step in Freefall's measured runs | 0.165 ms raw CDP over loopback (`plan/PLAN.md:61`) |
| Failure mode | silent, when the UI moves or the tree changes | loud, when the selector or API is gone |
| Build cost | three native backends, three permission models, signing and notarization, macOS-only frameworks | one extension, one bridge, one protocol |
| iOS | impossible | also impossible to attach; own-webview only |

**So the plan does not get replaced; its floor moves.** The universal path makes *reach* free — every browser
becomes reachable without a port per engine — and it makes *depth* expensive and probabilistic. The existing
two-tier shape (Chromium full-drive, Firefox/Safari scripting-only, iOS own-webview-only) becomes three tiers the
other way up: OS-level input as the universal floor, the extension as the precision layer on top where it exists,
and iOS unchanged as a ceiling in both directions.

The one thing the class cannot give Handcium, and Handcium already has, is inspection: network, console, storage
and exact DOM. Freefall has no equivalent of any of it. So the honest framing is not "universal *or* deep" but
**universal reach at OS speed underneath, CDP depth on top for the engine we can reach** — with the cost being one
native backend per OS, and the risk being that the universal layer's per-step latency is the model's, not the
machine's.

---

## What this report did not do

- **Did not run any of it.** No Freefall build, no macOS capture, no Skydive session. Every number quoted is
  either OpenAI's vendor claim or Freefall's own committed benchmark; none was reproduced.
- **Did not read every repo in the field.** 1,388 repositories match the name; 15 were measured. Rows marked
  "thin" mean *small*, not *bad* — `NanoSkydive` is honest about being ~900 lines.
- **Did not settle which of Freefall's speed numbers survive a Skydive-class task benchmark.** Freefall has no
  OSWorld-style result; OpenAI's 5× on OSWorld 2.1 has no open reproduction.
- **Did not test Windows or Linux backends.** They are read from source, not run; Freefall itself labels both
  platforms preview, and its own protocol notes mark the Windows/Linux draw capability TODO
  (`protocol/README.md:19`).
