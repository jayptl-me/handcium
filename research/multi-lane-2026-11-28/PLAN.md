# Plan: one browser MCP, many lanes at once

28 Nov 2026. Backed by the four research reports beside this file (`1-` to `4-`), each written from real
source and docs, with UNVERIFIED marked where nothing authoritative was found.

## Verdict

It is possible without a second browser and without losing the logins. The platform already models the
thing we need: a debugger session belongs to a **tab**, not to an extension, so one extension can serve many
tabs at once. Our code is what is single-tenant, not Chrome. Three facts decide the design:

| Fact | Source | What it means for us |
|---|---|---|
| `chrome.debugger` attaches **per tab**; one extension may hold many | Chrome debugger API doc, `Debuggee` carries `tabId` | Delete the global `attachedTabId`; make it a map keyed by tab |
| The frame veto is **per tab**, never extension-wide | `debugger_api.cc`, `ExtensionMayAttachToWebContents` | One tab being refused must not stop the others; treat it as a per-lane error |
| `chrome.scripting.executeScript` takes **one `tabId` per call** | Chrome scripting doc | Reads are already per-tab and safe to run across lanes; this is our primary path |

So the shape is: **one bridge, one browser, N lanes, and a tab-level lease.** Not processes, not ports.

## The design

1. **The bridge mints the lane id.** A connection is not a session and `clientInfo` is self-reported and
   explicitly not for security decisions, so the caller cannot be trusted to name itself. The bridge issues a
   `lane` handle on connect; every call carries it back.
2. **The tab is the unit of isolation.** A lane owns only tabs the extension opened for it (`ours:true`).
   A tab the owner is using is never claimed, and a shared tab is opt-in by explicit name.
3. **Serialise per tab, parallel across tabs.** One queue per tab. A slow lane blocks its own tab and
   nothing else. There is no global lock anywhere.
4. **A tab is a lease with a TTL**, refreshed by each call. On expiry or a failed call the bridge closes
   that lane's tabs and frees them. **A command is never replayed** — the repo already decided this, and a
   retried click is worse than a reported failure.
5. **An expired lane handle errors loudly.** It forces re-attach rather than hanging, the way a dead MCP
   session is meant to answer.

## Why not the two obvious alternatives

| Option | Why it loses here |
|---|---|
| **One bridge per port, one lane each** | `http://127.0.0.1/*` does match every localhost port, so the permission is legal. But the extension long-polls one bridge, and one extension cannot be told "be lane 3". We would need one extension per port, which is the same extension loaded N times and N sets of `chrome.storage` to keep in step. More moving parts than a lane id. |
| **A second browser or profile per lane** | Needs a second login for WhatsApp, which is capped at a small number of linked devices, and it loses the "the owner is already signed in" property that makes this MCP worth having. It also means launching a browser, which this repo's own rules forbid. |

Keep the port fixed at 9777 for now. If we ever want two bridges, the wildcard `http://127.0.0.1/*` makes
it legal, and the lane id already travels in the payload so the design survives that change.

## Phases

### Phase 0 — make it survive overnight (prerequisite; without this nothing else holds)
- [ ] Move the long-poll out of the MV3 service worker into the offscreen document. The worker dies after
      30s idle and a pending `fetch` does not keep it alive; a document does. Only one offscreen document is
      allowed, so it must also keep serving the video muxer.
- [ ] Add a watchdog: if `/health` shows queued commands and no poller for 60s, the bridge records a
      `deaf` event with a timestamp so the failure is visible instead of silent.
- [ ] Prove recovery: kill the extension host, confirm it re-polls on its own without a human click.

### Phase 1 — tenancy in the bridge
- [ ] `POST /lane` mints a lane id (random, opaque) and returns it.
- [ ] Every `/request` carries `lane`; a missing or unknown lane is refused with a clear error.
- [ ] Per-lane tab registry replaces the implicit "whoever attached last".
- [ ] Per-tab queue with fair ordering; per-lane TTL lease refreshed on every call.
- [ ] A test: two lanes, two tabs, interleaved reads, each seeing only its own tab.

### Phase 2 — the extension stops keeping global state
- [ ] `attachedTabId` becomes `Map<lane, Set<tabId>>`.
- [ ] `ownedTabs` becomes per lane; a lane can only touch tabs it opened.
- [ ] Attach/detach become per tab, so lane A on ChatGPT is never disturbed by lane B on WhatsApp.
- [ ] The one infobar cancels **all** attachments at once — so a detach must be recoverable per lane,
      never treated as fatal for the whole extension.

### Phase 3 — the tools a lane actually needs
- [ ] WhatsApp: search, open by phone, read messages, type, send (already built, no debugger).
- [ ] Per-site packs: ChatGPT, and any other site the owner names, built the same way as the WhatsApp
      helpers — scripting first, debugger only when a read genuinely needs network bodies or real input.
- [ ] Every tool takes the lane handle, so one MCP server process per harness can share the bridge safely.

### Phase 4 — prove it
- [ ] Two real lanes at once: one on WhatsApp, one on ChatGPT, for ten minutes, with a log showing whose
      tab each command touched.
- [ ] Kill one lane mid-job; prove the other lane is unaffected and the dead lane's tabs are freed.
- [ ] Run the existing suites plus a new concurrency suite.

## What is broken right now

The bridge is up as a launchd service, but **the extension has stopped polling** (`polls: 0`, `pollers: 0`)
and will not restart itself even with a tab event. It needs one reload in Dia's extensions page. That
failure is itself the argument for Phase 0: a lane that dies silently is exactly the head-of-line blocking
the research warned about.

## Open questions for the owner

1. Should a lane be allowed to open tabs on a site it was not specifically given, or must every site be
   named per lane first?
2. When a lane's lease expires, should its content be left open for the owner to look at, or closed?
