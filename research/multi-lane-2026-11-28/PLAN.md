# Plan: one browser MCP, many lanes at once

28 Nov 2026. Backed by the four research reports beside this file (`1-` to `4-`). Every claim below either cites a
source there, or is marked UNVERIFIED.

## Verdict

Several lanes can share one MCP and one browser without a second login, but **not in parallel for page work**. Two
facts decide everything:

1. **The platform is already multi-tenant.** A debugger session belongs to a *tab*, not an extension, and
   `chrome.scripting` takes one `tabId` per call. Our single global `attachedTabId` is our invention, not a limit.
2. **Dia only runs one tab at a time.** This repo already records it: "Dia freezes background tabs (timers,
   fetches, awaited JS stall) … Every page tool fronts the tab first. If a call times out, the tab was not
   focused" (`AGENTS.md:108`). So anything that awaits inside a page runs on one tab at a time, full stop.

The honest shape is therefore: **independent lanes, each owning its own tab and never detaching another's, taking
turns on the one live tab.** Not two lanes executing page JS simultaneously. That is a scheduling problem in our
code, and it is achievable; true page parallelism is not, without a second browser.

## What the research settled

| Question | Answer | Source |
|---|---|---|
| Can one extension drive many tabs? | Yes, no documented cap; sessions are per `tabId` | Chrome debugger doc |
| Does a vetoed tab poison the others? | No — the frame check is per tab | `debugger_api.cc`, `ExtensionMayAttachToWebContents` |
| Do two different sites in one profile interfere? | No — cookies are per domain within a profile | report 3 |
| Can two accounts of the *same* site share a profile? | No — the second login overwrites the first | report 3 |
| How many browsers can link to one WhatsApp account? | Four linked devices, phone included; the fifth is refused | report 3, WhatsApp help |
| Does the MCP spec allow a hidden server-side session? | **No.** Revision `2026-07-28` removed protocol sessions and the `initialize` handshake; cross-request state MUST be an explicit identifier the client passes | MCP spec, via report 4 |
| Can many clients share one stdio server? | No — one client per process, and `clientInfo` is self-reported and explicitly not for security | report 4 |
| How do real systems isolate? | Per-session queue + TTL reaping (WebDriver, Selenium Grid), Playwright MCP per-client contexts | reports 1 and 4 |
| What failure must we design out? | Steel Browser serves one session and tells the second client `"released"` — a silent lie | report 1 |

## The design

1. **The bridge mints the lane id.** The spec now *requires* an explicit identifier rather than an implicit
   session, and `clientInfo` cannot be trusted. Every call carries the handle back.
2. **The tab is the unit of isolation.** A lane owns only tabs it opened (`ours:true`). A shared tab is opt-in by
   name. A tab the owner is using is never claimed.
3. **Serialise the foreground; queue per tab.** Because only one tab is live, the scheduler activates a tab for
   the duration of its command and releases it. A slow lane costs the others latency, never a wrong tab.
4. **A tab is a lease with a TTL**, refreshed per call. Expiry frees the lane's tabs. **Commands are never
   replayed** — the repo already decided that, and a retried click is worse than a reported failure.
5. **An expired lane errors loudly**, never silently "releases" the way Steel does.
6. **No second Dia profile** until the bridge carries poller identity. Today `tools/bridge.py:192-206` hands a
   command to whichever poller polls first, so two profiles on one bridge would produce silent wrong-tab actions.

## What this buys, and what it costs

| | Before | After |
|---|---|---|
| Two lanes, two sites | Second `attach` detaches the first | Each lane keeps its tab; no detaching |
| A slow lane | Blocks everything | Costs the others latency only |
| A crashed lane | Leaves a claimed tab forever | Lease expires, tabs freed |
| Page work in parallel | — | **Still not possible**; queued instead |

## Phases

### Phase 0 — survive (prerequisite; nothing else holds without it)
- [ ] Move the long-poll out of the MV3 service worker into the offscreen document. The worker dies after 30s
      idle and a pending `fetch` does not keep it alive; a document does. Only one offscreen document is allowed,
      so it must also keep serving the video muxer.
- [ ] Watchdog: `/health` showing queued commands and no poller for 60s writes a `deaf` event with a timestamp.
- [ ] Prove recovery: kill the extension host, confirm it re-polls with no human click.

### Phase 1 — tenancy in the bridge
- [ ] `POST /lane` mints an opaque handle; every `/request` carries it; an unknown lane is refused loudly.
- [ ] Per-lane tab registry replaces "whoever attached last".
- [ ] Per-tab queue plus a foreground scheduler that activates then releases a tab.
- [ ] Per-lane TTL lease, refreshed on each call; expiry closes that lane's tabs.
- [ ] Test: two lanes, two tabs, interleaved reads, each seeing only its own tab, with the log naming whose tab
      each command touched.

### Phase 2 — the extension stops keeping global state
- [ ] `attachedTabId` becomes a per-lane map; `ownedTabs` becomes per lane.
- [ ] Attach/detach per tab, so one lane's failure is never fatal for the extension.
- [ ] Note the single browser-wide infobar: one click cancels **every** attachment, so re-attach must be routine.

### Phase 3 — what a lane needs
- [ ] WhatsApp: search, open by phone, read, type, send — already built, no debugger.
- [ ] A site pack per site the owner names, built scripting-first.
- [ ] Every tool takes the lane handle so one stdio process per harness can share the bridge safely.

### Phase 4 — prove it
- [ ] Two real lanes for ten minutes, one WhatsApp and one ChatGPT, with a log of tab ownership.
- [ ] Kill one lane mid-job; the other is unaffected and the dead lane's tabs are freed.
- [ ] Run the existing suites plus a new concurrency suite.

## Where it is right now

| Item | State |
|---|---|
| Research | 4 reports, committed |
| Plan | this file |
| Repo | clean, all committed |
| Bridge | launchd service, running |
| **Extension** | **deaf — `polls: 0`; needs one reload in Dia's extensions page** |

## Open questions for the owner

1. May a lane open a tab on a site it was not specifically given, or must every site be named per lane first?
2. When a lane's lease expires, should its tabs be closed, or left open for the owner to look at?
