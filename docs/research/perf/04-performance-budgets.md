# 04 — Performance budgets, and what Jay meant by "OpenSkydive"

Brief: `plan/briefs/B4-performance.md`. Mode: research only. Every number carries a source and a unit; numbers I estimated are marked **ESTIMATE**. "No published number found" appears where it is true.

Jay's words, verbatim: "very, very, very optimized ... native level performance ... sub-millisecond level ... there is something called OpenSkydive and something like that, we shall be compatible, Handcium should be like that."

---

## Part A — the latency ladder

Ordered slowest to fastest, from the slowest path a Handcium command can take to the fastest. One honest caveat first: published per-command numbers are scarce, so the top of this ladder is estimates and the bottom is measured. Where two rows are within a few ms of each other (safaridriver vs adb-CDP, BiDi vs extension messages), the ordering could flip on a given machine.

| # | Path | Typical round trip | What dominates the cost | The floor | Source |
|---|------|--------------------|--------------------------|-----------|--------|
| 1 | `safaridriver` (Safari WebDriver) | ~10–50 ms per command **ESTIMATE** (no published per-command number found) | One HTTP round trip per command plus Safari's single-session, WebKit-automation quirks; Safari sessions measure 20–30% slower than Chrome overall | Tens of ms; the per-command HTTP model and one-session-at-a-time limit cannot be removed | [helpmetest Safari automation guide](https://helpmetest.com/blog/safari-test-automation/) (20–30% slower, sessions); per-command ms = ESTIMATE |
| 2 | adb-forwarded CDP (Android WebView over USB) | ~2–30 ms **ESTIMATE** (no published number found) | The adb forwarding layer over USB/network, plus device flakiness and forward dropouts; once forwarded it behaves like loopback CDP plus that hop | ~2 ms over healthy USB; the adb hop itself is the added cost and cannot go below USB latency | [remote-browser.dev Playwright ConnectOverCDP Android](https://remote-browser.dev/blog/playwright-connectovercdp-android); [Chrome remote debugging docs](https://developer.chrome.com/docs/devtools/remote-debugging) |
| 3 | Extension API call (`chrome.tabs.sendMessage` to a content script) | **10–15 ms measured**, ~40 messages/s | The extension message-passing transport (`runtime.sendMessage` under the hood), which is surprisingly slow — this is a real bottleneck, not a fast path | ~10 ms measured; ~40 msg/s ceiling on this transport | [ExpertBeacon: Chrome extension message passing](https://expertbeacon.com/chrome-extension-message-passing-an-expert-guide/) — empirical, independently measured |
| 4 | WebDriver BiDi (Chrome) | **1.47 ms** for a JS eval (Chrome 142); **7.85 ms/call** in an earlier run | BiDi-in-Chrome is layered on top of CDP, so it pays the CDP cost plus its own session/protocol layer: ~9x raw CDP | ~1.5 ms today on Chrome; on Firefox the same benchmark measured **0.21 ms**, so the floor is sub-millisecond, Chrome's implementation just is not there | [chromium-bidi issue #3974](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974) and [benchmark.md](https://github.com/GoogleChromeLabs/chromium-bidi/blob/main/docs/benchmark.md) — vendor-run benchmark of their own stack |
| 5 | Native messaging hop (browser → native host over stdio) | ~1–5 ms **ESTIMATE** (no published per-message latency found) | Binary-framed JSON over stdio: framing + JSON parse + a pipe read/write. Size caps: **1 MB max from host to browser, 64 MB to host** (per-message ceiling, not latency) | The pipe itself is microseconds; the JSON framing and the browser's message pump are the cost. One secondary source claims ~100 messages processed per event-loop tick | Size caps: [w3c/webextensions issue #849](https://github.com/w3c/webextensions/issues/849) + [NativeMessagingHosts](https://github.com/guest271314/NativeMessagingHosts); 100/tick claim: [zread mcp-chrome analysis](https://zread.ai/hangwin/mcp-chrome/32-native-message-protocol-efficiency); latency = ESTIMATE |
| 6 | localhost WebSocket hop (our bridge, generic) | ~0.1–0.5 ms **ESTIMATE** | Loopback RTT + WebSocket framing + JSON encode/decode of the payload | ~0.1 ms for a small frame; payload size then dominates | No published loopback-WS number found; consistent with the raw-CDP measurement below (CDP *is* a loopback WebSocket) — ESTIMATE |
| 7 | In-page injected JS (script resident in the page, triggered via CDP `Runtime.evaluate`) | ~0.2–1 ms + the eval's own work | The CDP round trip to trigger it, plus whatever the injected function does (a DOM read of any size dwarfs the hop) | ~0.17 ms trigger (the raw CDP floor below); the injected work itself can be microseconds | Same source as row 8 |
| 8 | Raw CDP round trip (loopback WebSocket, trivial command) | **0.1651 ms** (Chrome 142) to **0.83 ms** (earlier run) | Almost nothing — loopback WebSocket to the browser process; this is the physical floor for anything that talks to the browser from outside | ~0.17 ms measured; sub-millisecond is real and proven here | [chromium-bidi issue #3974](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974) — same benchmark as row 4 |

Ladder in one line: safaridriver → adb-CDP → extension messages → WebDriver BiDi → native messaging → localhost WebSocket → injected JS → raw CDP, from tens of ms down to ~0.17 ms.

---

## Part B — published numbers

Vendor claim vs independent measurement is marked per row.

| Claim | Number | Unit | Kind | Source |
|---|---|---|---|---|
| Raw CDP round trip (JS eval, loopback WS) | 0.1651 | ms | Vendor-run benchmark (chromium-bidi project, Chrome 142); methodology published but not independently replicated | [chromium-bidi #3974](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974) |
| Raw CDP round trip, earlier run | 0.8259 | ms/call | Vendor-run benchmark, same project | [chromium-bidi #3974](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974) |
| WebDriver BiDi vs CDP in Chrome | 1.4739 vs 0.1651 (~9x) | ms | Vendor-run benchmark; also tracked as a Chromium issue | [#3974](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974); [issues.chromium.org 475205610](https://issues.chromium.org/issues/475205610) |
| WebDriver BiDi on Firefox | 0.21 | ms | Vendor-run benchmark | [chromium-bidi benchmark.md](https://github.com/GoogleChromeLabs/chromium-bidi/blob/main/docs/benchmark.md) |
| Classic WebDriver (W3C HTTP) on Chrome | 1.3714–6.8770 | ms/call | Vendor-run benchmark | [#3974](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974) |
| Extension message (`tabs.sendMessage`/`runtime.sendMessage`) | 10–15, ~40 msg/s ceiling | ms; msg/s | Empirical, independent of any vendor | [ExpertBeacon](https://expertbeacon.com/chrome-extension-message-passing-an-expert-guide/) |
| Native messaging message-size ceiling | 1 (host→browser) / 64 (browser→host) | MB per message | Official Chrome behavior, documented in the extensions issue | [w3c/webextensions #849](https://github.com/w3c/webextensions/issues/849) |
| Native messaging per-message latency | none found | — | **No published number found** — this is a gap we will have to measure ourselves | — |
| Playwright vs Puppeteer, comparable task suite | 4.513 vs 4.784 | s total (near-identical) | Third-party benchmark (independent) | [miyaip comparison](https://miyaip.com/blog/playwright-vs-puppeteer); [skyvern comparison](https://www.skyvern.com/blog/puppeteer-vs-playwright-complete-performance-comparison-2025/) |
| Playwright vs Puppeteer, median latency in one workload | 268.4 vs 471.2 (Playwright ~43% lower) | ms | Third-party benchmark (independent) | [tech-insider 2026](https://tech-insider.org/playwright-vs-puppeteer-2026/) |
| Playwright warm-path PDF render | 3 vs 48 (Playwright vs Puppeteer) | ms | Third-party benchmark (independent) | [pdf4.dev HTML-to-PDF benchmark](https://pdf4.dev/blog/html-to-pdf-benchmark-2026) |
| `JSON.stringify` of a ~5 MB object | ~50–200 | ms | Independent write-ups; V8 confirms big gains but large nested graphs stay slow | [V8 blog](https://v8.dev/blog/json-stringify); [jsonic guide](https://jsonic.io/guides/json-performance-javascript) |
| `JSON.stringify` of a ~7 MB object graph | ~500–1500 (worst case, one issue reports ~2.5x regression) | ms | Independent issue report | [jsse issue #649](https://github.com/pmatos/jsse/issues/649) |
| Schema-driven serialize (`fast-json-stringify`) vs native | 2–10x faster | ratio | Library's own claim (vendor) | [fastify/fast-json-stringify](https://github.com/fastify/fast-json-stringify) |
| safaridriver per-command latency | none found (sessions 20–30% slower than Chrome overall) | — | **No published number found** | [helpmetest](https://helpmetest.com/blog/safari-test-automation/) |
| adb-forwarded CDP latency | none found | — | **No published number found** | — |
| Screenshot cost (CDP `Page.captureScreenshot`) | none found as a single number; scales with viewport and PNG encode | — | **No published number found** | — |

Reading of Part B: the two ends of the ladder are well-evidenced (raw CDP sub-millisecond; extension messages ~10 ms), the middle (native messaging per-message latency, safaridriver, adb-CDP, screenshots) has no published numbers and must be measured on our own loopback before any budget is enforced.

---

## Part C — proposed budget table (PROPOSAL, not a measurement)

Proposed p50/p99 targets for Handcium's six commands, transport assumed = our bridge over a loopback WebSocket to a resident in-page agent, Chrome only. Safari/`safaridriver` and adb paths get their own budgets later, off the measured numbers Handcium does not have yet. Sub-millisecond honesty is stated per row.

| Command | p50 target | p99 target | Sub-ms? | Why |
|---|---|---|---|---|
| `status` (bridge up, which tab) | **0.5 ms** | **2 ms** | Yes | No page work: a liveness answer from bridge-local state, one loopback hop. The raw-CDP floor (0.17 ms) proves the transport allows it |
| `click` | **2 ms** (command dispatched + event fired) | **20 ms** | Dispatch yes; full settle no | The hop can be sub-ms; the page's own event handlers and layout after the click are not ours to control, so the *acknowledged* click can be sub-ms but *click-then-page-settled* cannot |
| `type` | **2 ms** (keystrokes dispatched) | **20 ms** | Dispatch yes; full settle no | Same shape as click: per-keystroke dispatch is transport-bound, input-event processing is not |
| `snapshot` (full DOM) | **30 ms** | **200 ms** | **No** | Dominated by walking the DOM and JSON-serialising it: a multi-MB snapshot costs ~50–200 ms in `JSON.stringify` alone. Sub-ms is physically impossible for a full DOM snapshot; only a structural/cached-delta snapshot could approach ms-level |
| `navigate` | **5 ms** (command ack) / **300 ms** (load complete) | **20 ms** / **2 s** | Ack yes; completion no | The ack is one hop; network fetch + render dominate completion and are outside any bridge's control. Budgeting navigation completion below ~300 ms p50 would be fiction |
| `screenshot` | **30 ms** | **150 ms** | **No** | Requires compositing the frame and PNG/JPeg encoding — real work on real pixels. Sub-millisecond is physically impossible; even native in-process capture does not do it |

Which can plausibly be sub-millisecond: `status`, and the dispatch/ack phase of `click`, `type` and `navigate`. Which cannot: `snapshot`, `screenshot`, and any command's "page settled" completion — the brief asked for plain speech, so: a screenshot cannot be sub-millisecond, and neither can serialising a full DOM.

Caveat, repeated so it is not lost: these are proposals derived from published third-party numbers, not measurements of Handcium. Before any of these becomes an enforced budget, Part B's "none found" rows (native messaging latency, our own loopback WS, snapshot serialization at our real payload sizes, screenshot encode) must be measured on Handcium itself.

---

## Part D — "OpenSkydive"

Checked the four candidates the brief names:

| Candidate | What it is | URL | Language | Performance reputation | Fits his sentence? |
|---|---|---|---|---|---|
| **SkyDive** | Open-source real-time network topology and protocols analyzer | [skydive-project/skydive](https://github.com/skydive-project/skydive) (skydive.network) | Go | Respected real-time analyzer, still maintained | **No.** A network-protocol analyzer has nothing for a browser-automation tool to be "compatible" with; nothing in its identity is "native-level sub-millisecond" |
| **Apache SkyWalking** | APM (application performance monitoring) / observability platform | [skywalking.apache.org](https://skywalking.apache.org/) | Java (+ agents) | Agent overhead ~10% CPU at high load, >5,000 trace segments/s ([SkyAPMTest/Agent-Benchmarks](https://skyapmtest.github.io/Agent-Benchmarks/)) — good, not "sub-millisecond native" | **No.** Observability platform; "compatible" makes no sense, and its reputation is percent-overhead, not sub-millisecond |
| **OpenSky** | Community ADS-B sensor network, free flight-tracking REST API | [opensky-network.org](https://opensky-network.org/) | Python/Java clients over REST | Rate-limited free API, research-oriented | **No.** Flight data; no performance identity that matches, no compatibility meaning for Handcium |
| **OpenSlide** | Vendor-neutral C library for reading whole-slide images (digital pathology) | [openslide.org](https://openslide.org/) | C | De-facto standard, high-performance tile-based reading | **No.** Pathology imaging; nothing to be compatible with for browser automation |

**Verdict: none of the four fits cleanly.** His sentence — "native level performance ... sub-millisecond level ... we shall be compatible" — describes a tool known for *native-speed, sub-millisecond* operation that Handcium should be *compatible* with. None of the four is in or near browser automation, and none carries a "sub-millisecond" reputation.

What he most plausibly meant instead (researched, not guessed as fact — this becomes a question for Jay):

- **Skyvern** ([Skyvern-AI/skyvern](https://github.com/Skyvern-AI/skyvern)) — an AI browser-automation agent, and the closest phonetic garble of "OpenSkydive" (sky-vern vs sky-dive) in Jay's space of tools. Domain fits; "sub-millisecond native" reputation does not, really.
- A garble of **ChromeDriver / chromedp / CDP-adjacent** naming — "native level, sub-millisecond" fits the raw-CDP floor (0.17 ms) this research confirmed, but no name close to "OpenSkydive" maps to it.
- A half-remembered name from an article or a past session, unresolvable from this search.

So the honest finding is: **the name cannot be settled by research; it needs Jay.** Recommended question for him, one line: "By 'OpenSkydive' did you mean Skyvern, or something else — where did you hear the name?"

---

## Sources used

- [chromium-bidi issue #3974 — BiDi vs CDP performance](https://github.com/GoogleChromeLabs/chromium-bidi/issues/3974) (numbers: 0.1651 / 1.4739 / 1.3714 / 0.8259 / 7.8471 ms; Firefox BiDi 0.21 ms)
- [chromium-bidi benchmark.md](https://github.com/GoogleChromeLabs/chromium-bidi/blob/main/docs/benchmark.md) — methodology
- [Chromium issue 475205610](https://issues.chromium.org/issues/475205610) — same bottleneck tracked upstream
- [ExpertBeacon — Chrome extension message passing](https://expertbeacon.com/chrome-extension-message-passing-an-expert-guide/) (10–15 ms, ~40 msg/s)
- [w3c/webextensions issue #849](https://github.com/w3c/webextensions/issues/849) and [guest271314/NativeMessagingHosts](https://github.com/guest271314/NativeMessagingHosts) (1 MB / 64 MB caps)
- [zread — mcp-chrome native message protocol efficiency](https://zread.ai/hangwin/mcp-chrome/32-native-message-protocol-efficiency) (100 msgs/tick claim)
- [V8 blog — JSON.stringify 2x](https://v8.dev/blog/json-stringify); [jsonic JSON performance guide](https://jsonic.io/guides/json-performance-javascript); [jsse issue #649](https://github.com/pmatos/jsse/issues/649); [fastify/fast-json-stringify](https://github.com/fastify/fast-json-stringify)
- [tech-insider Playwright vs Puppeteer 2026](https://tech-insider.org/playwright-vs-puppeteer-2026/); [miyaip comparison](https://miyaip.com/blog/playwright-vs-puppeteer); [skyvern comparison](https://www.skyvern.com/blog/puppeteer-vs-playwright-complete-performance-comparison-2025/); [pdf4.dev benchmark](https://pdf4.dev/blog/html-to-pdf-benchmark-2026)
- [helpmetest — Safari test automation 2026](https://helpmetest.com/blog/safari-test-automation/) (Safari 20–30% slower)
- [remote-browser.dev — Playwright ConnectOverCDP Android](https://remote-browser.dev/blog/playwright-connectovercdp-android); [Chrome remote debugging docs](https://developer.chrome.com/docs/devtools/remote-debugging)
- [skydive-project/skydive](https://github.com/skydive-project/skydive); [SkyAPMTest/Agent-Benchmarks](https://skyapmtest.github.io/Agent-Benchmarks/); [OpenSky API docs](https://openskynetwork.github.io/opensky-api/); [openslide.org](https://openslide.org/)
