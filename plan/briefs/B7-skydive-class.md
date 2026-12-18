# B7 — The Skydive class: what OpenAI shipped, what Freefall open-sourced, and what makes them fast

MODE: research only. Read-only on this machine. You write exactly one file and touch nothing else.
Do not clone a repo into this project; read it through GitHub's web UI or a scratch clone under
`/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/`, which you create and which is yours to read.

## Why — Jay's words, 17 Dec 2026

"There is a GitHub repo called Freefall or OpenSkydive. There is a lot of open source, ChatGPT announced their
new feature called Skydive. A lot of people just open source their version of Skydive. So that is what my goal is."

So this is not a curiosity. **This class is Handcium's reference.** An earlier pass wrongly concluded that
"OpenSkydive" named none of them and closed the question. That was wrong: the class exists, is named, and is
shipping. This brief exists to extract what it actually does.

## Part A — the original, from the source
Read OpenAI's own announcement (`https://openai.com/index/meet-skydive/`, announced 14 Dec 2026) and record
verbatim what it claims: platforms, who gets it, the speed multipliers (10×, 17× Default, 26× Fastest), how a
user stops it, what the user can see while it runs, and what it does NOT do. Mark each as a vendor claim.

## Part B — Freefall, the leading open-source version
`github.com/walidboulanouar/freefall` (MIT). Answer, at `file:line` in the real repo:
1. Language, stack, and what it binds to natively (Swift? Rust? Electron?).
2. **How it sees the screen** — ScreenCaptureKit, region capture, downscaling, frame differencing? What is the
   capture rate and does it stream frames to a model continuously or on demand?
3. **How it acts** — Accessibility API (`AXUIElement`), synthetic events (`CGEvent`), both? Where does it choose
   one over the other? This is the decisive design question for us.
4. **How the model layer works** — how a model is chosen, whether local models are supported, how tool/action
   schemas are described to the model.
5. **Safety model** — what needs user confirmation, what the kill switch is.
6. **Its own speed claims**, and whether they are measured or asserted.
7. Anything it does specifically for **browsers** — does it drive a browser at the DOM level, or only as pixels
   and clicks?

## Part C — the field
Find the other openly published versions of the same idea (the "15 more" lists are a starting point, not a
source of truth). One row each: repo, license, platform, stack, whether it is model-agnostic, stars, last commit.
Say plainly which of them are real and maintained and which are 30-minute reimplementations.

## Part D — what actually makes them fast
This is the part that matters. Name the concrete techniques, not the adjectives: native input instead of a
synthetic browser API, region-limited capture, downscale before model, speculative or batched actions, a local
model, streaming rather than request-response. For each, say whether Handcium could adopt it, and what it costs.

## Part E — the consequence for Handcium's architecture
Answer this directly: if the Skydive class drives a computer at OS level, then a universal path exists that needs
**no browser extension at all** — pixels, clicks and keystrokes work on Safari, on every Chromium fork, and on
any app that is not a browser. Say what that means for the two-tier extension plan we already hold
(Chromium full-drive, Firefox/Safari scripting-only, iOS own-webview-only). Do not design it; state the trade-off
between the universal OS path (works everywhere, no DOM) and the deep extension path (DOM and CDP, Chromium mostly).

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/browsers/07-skydive-class.md`
Tables for B and C, a numbered technique list for D, a short trade-off section for E.

## Rules
- Quote the repo and the vendor page. Not a blog, unless you mark it as secondary.
- No code, no scaffolding, no plan, no implementation.
- If a repo cannot be read, say so for that row and move on. Do not guess what it does.

## Stop
Reply with a table: what you read and where, the one technique that most explains the speed, and the trade-off
in one sentence.
