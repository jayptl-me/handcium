# How existing browser/agent MCP servers handle concurrent lanes

Read-only research, 28 Nov 2026. Every claim below is from a raw source file fetched from the project's
default branch, or from the repo's own metadata. Line numbers are from the file as fetched. Anything I
could not open is marked **UNVERIFIED** and is never given a line number.

Repo state at the time of reading (GitHub API, `default_branch` = `main`):

| repo | stars | last push | note |
|---|---|---|---|
| microsoft/playwright-mcp | 40,228 | 2026-11-27 | source moved out of this repo, see below |
| browserbase/mcp-server-browserbase | 3,397 | 2026-07-20 | **archived** |
| browserless/browserless | 13,964 | 2026-11-27 | |
| steel-dev/steel-browser | 8,021 | 2026-11-28 | exists, very active |
| browser-use/browser-use | 122,252 | 2026-11-28 | |
| modelcontextprotocol/servers | 92,306 | 2026-11-27 | no puppeteer/playwright server left in `src/` |

**Where the Playwright MCP source actually lives now.** `microsoft/playwright-mcp` `src/README.md:1-3`
says: "Playwright MCP source code is located in the Playwright monorepo … `packages/playwright-core/src/tools/mcp`".
All Playwright MCP line references below are from `microsoft/playwright`, path
`packages/playwright-core/src/tools/mcp/<file>`.

**The reference puppeteer/playwright servers.** `modelcontextprotocol/servers` now contains only
`src/everything` (full tree filter of `src/*`). The puppeteer and playwright reference servers are no
longer there; where they went is **UNVERIFIED** — I did not confirm the destination repo or the archive
branch.

---

## Table

| project | unit of isolation | how concurrency is enforced | source |
|---|---|---|---|
| **playwright-mcp** (default, no `--isolated`) | one **browser context** per MCP connection, over one shared browser | Each connection asks the factory for its own context; a `SimpleBrowserContextFactory` returns exactly one context and **throws** if a new one is requested. Idle timer is per client, so an idle client does not hold a context open while others work. | `program.ts:162` (`browser.contexts()[0] ?? await browser.newContext(...)`), `program.ts:169-171`, `index.ts:56-61` (`newContext` throws `'Creating a new context is not supported in SimpleBrowserContextFactory.'`) |
| **playwright-mcp** `--isolated` | one **browser process** per client | A separate browser is launched per client; a second client on the same profile is refused outright. | `browserFactory.ts:76-77` (`createIsolatedBrowser`), `browserFactory.ts:204`: `Browser is already in use for ${userDataDir}, use --isolated to run multiple instances of the same browser` |
| **playwright-mcp** `--shared-browser-context` | **none** — one context for everybody | This flag exists purely to restore single-tenant behaviour: it is documented as "reuse the same browser context between all connected HTTP clients". It is the legacy mode, not the default. | `program.ts:82`, `program.ts:109` (`const useSharedBrowser = config.sharedBrowserContext \|\| config.browser.isolated;`) |
| **playwright-mcp** `--extension` (drives the user's **real Chrome**) | **one tab group per MCP session**, inside the user's single browser | The session's name becomes the tab-group title and its colour the tab-group colour; `--background` stops an agent activating tabs or focusing the window. The extension connection carries these as request headers, so each client's tabs are visibly and programmatically separated. | `program.ts:66-69` (`--background`, `--no-tab-group`, `--session-name`, `--session-color`), `extensionContextFactory.ts:23-38` (`tabGroup`, `x-playwright-extension-tab-group`, `-title`, `-color`), `config.ts:52-77` (`extension`, `isolated`, `idleTimeout`, `sharedBrowserContext`) |
| **browserbase/mcp-server-browserbase** (archived) | **remote session id** + **persisted context id** (a saved logged-in profile) | One `SessionManager` per server process keeps a `Map<string, BrowserSession>`; user-supplied ids are used raw, the default session gets a timestamp+UUID id. Concurrency is not locked — only the *creation of the default session* is serialised with a promise used as a mutex. Sessions being cleaned up are tracked in a `Set` so cleanup cannot double-run. | `src/sessionManager.ts:86-94` (`private browsers: Map<string, BrowserSession>`, `defaultBrowserSession`, `activeSessionId`, `defaultSessionCreationPromise` = "Mutex to prevent race condition when multiple calls try to create default session simultaneously", `cleaningUpSessions: Set<string>`), `src/sessionManager.ts:77-84` (session id strategy), `src/sessionManager.ts:53-57` (`context: { id: contextId, persist: true }`) |
| **browserless** | **one browser instance per session**, in a container | A hard cap plus a waiting room: `MAX_CONCURRENT_SESSIONS` (env `CONCURRENT`) sessions run, `QUEUE_LENGTH` (env `QUEUED`, default `10`) wait, and `CONNECTION_TIMEOUT` bounds the wait. Sessions are tracked per browser instance in a `Map`. | `src/config.ts:29-43` (env names `CONCURRENT`/`MAX_CONCURRENT_SESSIONS`, `QUEUED`/`QUEUE_LENGTH`), `src/config.ts:265-273` (`concurrent`, `queued = … ?? '10'`, `timeout`), `src/config.ts:404-417` (`getConcurrent()`, `getQueued()`), `src/browsers/index.ts:71` (`protected browsers: Map<BrowserInstance, BrowserlessSession>`) |
| **steel-dev/steel-browser** | **one session per server** — a hard single-tenant lock | The server holds a single `activeSession`; a request naming any other session id is answered as a finished session rather than served. | `api/src/modules/sessions/sessions.controller.ts:97` (`if (sessionId !== server.sessionService.activeSession.id) {` … `status: "released"` at `:101`) |
| **browser-use/browser-use** | **one `Browser` object per agent** (own context, or its own `cdp_url` cloud browser) | No multiplexing in the browser layer: the agent owns the browser it was constructed with and drives pages directly. Nothing in the file I read shares one browser between agents. | `browser_use/browser/browser.py` (1418 lines; `cdp_url` handling, `new_page`, `cdp_client`), `browser_use/browser/local.py` |
| **modelcontextprotocol/servers** puppeteer/playwright entries | n/a | No longer present under `src/` (only `src/everything` remains). Destination **UNVERIFIED**. | repo tree, `src/*` |

---

## What actually breaks under two simultaneous clients

Not "it may conflict" — these are the concrete failures each design is built to prevent, and the ones we
share today.

**One global tab pointer (our current design).** Lane A calls `attach` on ChatGPT, lane B calls `attach`
on WhatsApp, and the single `attachedTabId` now points at B. A's next `eval`, `snapshot`, `shot` or `type`
runs against B's page. Nothing errors. The symptom is a lane confidently reporting on the wrong page — the
worst class of bug, because the output looks valid. The same shape appears in `release`: it closes "the
tabs we opened", so A's `release` closes the tab B is working in.

**One command queue (our current design).** Commands from both lanes sit in one FIFO. A's `wait_for` and
B's `batch` interleave, so per-command latency becomes the sum of both lanes' work, and a `timeout` on A's
command can be caused by B's traffic rather than by A's page. Worse with the stale-poller bug already
fixed in this repo: `drop_stalled` closes the connection a command was sent to — with two lanes, the
"caller's timeout" that triggers it may belong to the other lane.

**Shared persistent profile, two servers** (playwright-mcp `browserFactory.ts:204`): the second one does
not silently misbehave — it fails loudly with `Browser is already in use for <userDataDir>, use --isolated`.
That is the good failure: an error, not a wrong answer.

**One context shared by every client** (playwright-mcp `--shared-browser-context`): every client sees and
can act on every tab; a `navigate` from one client moves the page under another. Microsoft keeps the flag
only for backwards compatibility; it is not the default.

**Single active session** (steel-browser `sessions.controller.ts:97`): the second client is not refused —
it is told its session is `"released"` with zero duration, which reads as success to a careless caller.
A silent lie is the failure mode to avoid copying.

**Capped concurrent sessions** (browserless `config.ts:265-273`): past the cap, callers queue up to
`QUEUED` and then time out. Clean and honest, but it needs a container per session, which we do not have.

**Racing default session creation** (browserbase `sessionManager.ts:91-92`): two simultaneous first calls
would each create a default session, so they serialise it with a promise-as-mutex. We have the same race in
a lazier form: two lanes calling `attach` on a cold bridge.

---

## What applies to us

### The pattern that fits: playwright-mcp's `--extension` mode

This is the closest published design to what we are: **one real, already-logged-in browser, driven by a
browser extension, serving several MCP clients at once.** Its answers map onto our pieces almost one to
one:

| playwright-mcp | our equivalent |
|---|---|
| MCP client connection = one session | one coding lane = one session id on `/request` |
| session name → tab-group title, session colour → tab-group colour | per-session tab ownership we already have as `ours: true` — make it `ours: <sessionId>` |
| one context per client, `newContext` refused on the simple factory | one tab per session, `attach` refusing a tab owned by another session unless `force:true` |
| per-client idle timer | a session lease with an idle expiry, so a lane that walks away releases its tab instead of blocking it |
| `--background` (do not activate tabs, do not focus the window) | we already front the tab before every call because Dia freezes background tabs — so we need a *per-session* focus rule, not "never focus" |
| `--no-tab-group` | a "don't create a tab for me, use this one" mode for a lane that was handed an existing tab |

Concretely, the minimum change to `dia-mcp` that matches the state of the art:

1. A `sessionId` on every request (default `"default"` so today's single caller keeps working).
2. `attachedTabId` becomes `Map<sessionId, tabId>`. This is the whole bug, in one line.
3. The command queue carries `sessionId`, and `INFLIGHT`/`POLLER_CONNS` bookkeeping stays as is — the
   stale-poller fix already keys on connections, so it survives the change.
4. `attach` refuses a tab another session owns (mirroring the existing `ours` rule, which is already the
   fix for the Cmd+Enter accident), and `release` closes only that session's tabs.
5. A per-session idle lease, so a dead lane's tab is freed without a human.

That is playwright-mcp's model with a browser we cannot restart, which is our one real constraint.

### The patterns that do not fit

- **browserless (container per session, queue + 429).** Right answer for a service selling browsers; we
  have one browser and one user. There is no second process to isolate into, and queueing makes two lanes
  slower rather than independent.
- **browserbase (remote sessions + persisted context id).** The `contextId` idea is worth stealing
  conceptually — it is a saved logged-in profile — but only as "the same Chrome profile, different tabs".
  The remote-session machinery is irrelevant locally.
- **steel-browser's single `activeSession`.** This is exactly the design we are trying to leave. Worth
  reading only as a warning about the failure mode: the second client was told `"released"` rather than
  refused.
- **playwright-mcp `--isolated` (process per client).** Needs a second browser; we must not launch or
  restart Dia at all (this repo's own AGENTS.md forbids it).
- **`--shared-browser-context`.** This is our current behaviour with a flag on it. Do not copy it as a
  design; copy it only as the compatibility default.

### One thing nobody in this set solves for us

Every project above isolates a *browser it controls*. We attach to a browser the owner is **also typing
in**. playwright-mcp's `--background` is the only acknowledgement of that, and it solves the opposite
problem (don't disturb the human). Our rule is stronger: an agent must never be one keystroke away from
the tab the owner is using. That rule already exists in this repo (`attach` refusing tabs we did not open,
`ours: true`); multi-lane does not relax it, it makes it per-session.

---

## Honest limits

- **UNVERIFIED:** where browserless actually enforces the `CONCURRENT` cap. `getConcurrent()` is defined at
  `src/config.ts:404-417` but a grep of `src/browsers/index.ts` for `getConcurrent`, `getQueued`, `limit`
  and `sessions.size` returned nothing, so the gate lives somewhere I did not open. The cap and queue exist
  as configuration; the enforcement site is not proved.
- **UNVERIFIED:** steel-browser's `sessionService.activeSession` definition — I read the controller that
  consumes it (`sessions.controller.ts:97`) but not `api/src/services/session.service.ts`, so "one session
  per server" is proved at the call site, not at the storage.
- **UNVERIFIED:** whether browser-use supports two agents on one browser safely. I read
  `browser_use/browser/browser.py` only; the file shows no session multiplexing, which is not the same as
  proving it is unsafe.
- **UNVERIFIED:** where the MCP reference puppeteer/playwright servers went.
- No blog posts, no summaries, no model memory were used for any line above.
