# B4 — Performance budgets, and what Jay meant by "OpenSkydive"

MODE: research only. Read-only on this machine. You write exactly one file and touch nothing else.

## Why
Jay's words: "very, very, very optimized ... native level performance ... sub-millisecond level ... there is
something called OpenSkydive and something like that, we shall be compatible, Handcium should be like that."
We must turn that into numbers we can be held to, and find out what the tool he named actually is.

## Part A — the latency ladder
Order the real paths a Handcium command can take from slowest to fastest, with a number for each where a
published one exists and a measured-on-loopback estimate where it does not:
in-page injected JS, extension API call, native messaging hop, localhost WebSocket, raw CDP round trip,
WebDriver BiDi, `safaridriver`, adb-forwarded CDP.
For each: typical round trip, what dominates the cost, and what the floor is.

## Part B — published numbers
Find real measurements, with sources: CDP round-trip latency, Playwright/Puppeteer per-action overhead,
WebDriver BiDi versus CDP, native-messaging throughput and its per-message ceiling, and the cost of JSON
serialising a large DOM snapshot. Say which numbers are vendor claims and which are independently measured.

## Part C — our budget table
Propose a budget, marked as a proposal and not a measurement, for these commands:
`status` (is the bridge up, which tab), `click`, `type`, `snapshot` (full DOM), `navigate`, `screenshot`.
Give p50 and p99 targets, say which of them can plausibly be sub-millisecond and which cannot be, and say so
plainly where sub-millisecond is physically impossible (a screenshot cannot be).

## Part D — "OpenSkydive"
Identify what he most likely named. Check at least: **SkyDive** (`skydive.network`, the open-source Go network
analyzer), **Apache SkyWalking**, **OpenSky**, **OpenSlide**. For each: what it is, URL, language, what its
performance reputation is. Then say which reading fits his sentence ("native-level, sub-millisecond, we shall be
compatible") and why. If none fits cleanly, say that and list what he might have meant instead — this becomes a
question for him, not a guess dressed as a fact.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/perf/04-performance-budgets.md`

## Rules
- Every number has a source and a unit. Mark ESTIMATE where you estimated.
- No code, no optimisation work, no plan. Research brief: do not edit any product file.
- Do not invent a benchmark. "No published number found" is a valid, useful finding.

## Stop
Reply with a table: the ladder with numbers, the three claims you trust most, and the OpenSkydive verdict.
