# Serving several MCP clients from one shared resource

Research lane 4, 28 Nov 2026. Read-only: no repo edits, no bridge run, no browser touched.
Sources are the MCP specification (read today) and two real MCP browser servers. Anything I
did not read myself is marked UNVERIFIED.

**Current revision is `2026-07-28`, and it changed the answer.** That revision *removed
protocol-level sessions* from Streamable HTTP and removed the `initialize` handshake. Any
design copied from the 2025 session model is now the legacy path.

---

## 1. The table

| Transport | Clients per process | Can it carry a tenant id | Source |
|---|---|---|---|
| **stdio** | **One, by construction.** The client launches the server as a subprocess; stdin/stdout are its only channel, one newline-delimited JSON-RPC message per line, "no per-request streams". | **No.** Body only. The only identity field is `_meta` `clientInfo` (self-reported, unverified). A tenant id must be an explicit tool argument. | [stdio binding, 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/stdio.md) |
| **Streamable HTTP, `2026-07-28`** | **Many.** "The server operates as an independent process that can handle multiple client connections"; every message is its own POST. | **Yes, in the body or a header** — but *not* as a session. Sessions were removed; each request is self-describing. | [streamable-http, 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http.md) |
| **Streamable HTTP, `2025-03-26` … `2025-11-25`** (legacy) | **Many.** | **Yes, natively:** server **MAY** assign `Mcp-Session-Id` on the `InitializeResult`; client **MUST** echo it on every later request; server answers `404` once it has ended the session and the client **MUST** re-initialize; `DELETE` + `Mcp-Session-Id` ends it. | [session management, 2025-06-18](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports.md) |
| **HTTP+SSE, `2024-11-05`** (deprecated) | Many. | Same as legacy sessions, but superseded and gone from the current revision. | replaced by Streamable HTTP, 2025-03-26 |

Two spec facts that settle the framing:

- **A stdio process is not a session.** "This implies that an open connection, such as a STDIO
  process, is not a conversation or session: clients may interleave unrelated requests on the
  same transport, and a server must not treat connection or process identity as a proxy for
  conversation or session continuity." ([statelessness](https://modelcontextprotocol.io/specification/2026-07-28/basic/index.md))
- **The protocol is stateless by decree.** "Servers **MUST NOT** rely on prior requests over the
  same connection to establish context… State that needs to span multiple requests **MUST** be
  referenced by an explicit identifier the client passes on each request." (same page)

So the spec does not merely permit an explicit handle for shared state — it requires one.

## 2. How a shared singleton is exposed safely

The sanctioned shape, straight from the statelessness rule: **the server hands out an explicit
identifier and the client passes it back on every call.** Not the connection, not the process,
not the transport.

Legacy gave you that identifier for free (`Mcp-Session-Id`, per-session server state, `404` when
the server drops it). `2026-07-28` deleted it and replaced it with per-request `_meta` carrying
protocol version, capabilities and *optional* `clientInfo` — which is exactly the split we need:
the transport stopped pretending to know who you are, so the application says so, explicitly.

Note also what `_meta` cannot do:

> "`io.modelcontextprotocol/clientInfo` and `io.modelcontextprotocol/serverInfo` are
> self-reported by the sender and are not verified by the protocol… Implementations **SHOULD
> NOT** use them to change the behavior of the client or server, and **SHOULD NOT** rely on them
> for security decisions." ([`_meta`](https://modelcontextprotocol.io/specification/2026-07-28/basic/index.md))

## 3. Concurrency patterns that real projects actually use

**WebDriver (W3C) — the canonical "many clients, one browser" model.** Sessions with per-session
state, an `active sessions` registry, **a per-session request queue** ("a queue of requests that
are currently awaiting processing"), session timeouts, a `session not created` error when the
browser is full, and cleanup that closes browsing contexts when the last session ends
([WebDriver §8 Sessions, §9 Timeouts](https://w3c.github.io/webdriver/)). That is
**sessions + per-session queue + timeout** — not one global mutex.

**Selenium Grid — the queue and the reaper, named.** Router → **New Session Queue** → Distributor
→ **Session Map** → Node, and a Node flag:

> `--session-timeout int 300` — "The Node will automatically kill a session that has not had any
> activity in the last X seconds. This will release the slot for other tests."
> ([Grid CLI options](https://www.selenium.dev/documentation/grid/configuration/cli_options/), [architecture](https://www.selenium.dev/documentation/grid/getting_started/))

**Playwright MCP — isolation by default, sharing as an explicit opt-in.** Each client gets its own
browser context; `--shared-browser-context` exists solely to "reuse the same browser context
between all connected HTTP clients". And it names the contended resource out loud: "A persistent
profile can only be used by one browser instance at a time, so concurrent MCP clients sharing the
same workspace will conflict. To run several clients in parallel, start each additional client
with `--isolated` or point it at a distinct `--user-data-dir`."
([playwright-mcp README](https://github.com/microsoft/playwright-mcp))

**chrome-devtools-mcp — one browser per server process**, with a documented "handling concurrent
sessions" section in its advanced-usage guide. The text of that section: **UNVERIFIED** (I read the
README and the link, not the guide body).

**What is *not* used by any of them:** a single global lock around the browser. Every one of them
splits the resource into per-client units and serialises *inside* a unit.

## 4. Failure modes of one global lock, and what real systems do

| Failure | What it looks like here | What real systems do |
|---|---|---|
| Head-of-line blocking | A lane's `shot` (139 ms) waits behind another lane's `attach` (250–350 ms) plus its whole job; four lanes × a ten-step job is seconds of pure queueing for work that would have run in parallel on different tabs. (Timings: this repo's AGENTS.md, 26 Nov.) | Per-tenant queue (WebDriver's per-session request queue); parallelism across units, serialisation within one. |
| A lane holds a tab for ever | The lane's agent finishes, or its client kills the process, and the tab stays claimed; every later lane is blocked or inherits a stranger's tab. | Lease with TTL, refreshed by activity (Grid `--session-timeout`); tab ownership scoped to the session. |
| A dead lane never releasing | Process gone, lock still set — no one can proceed and nothing detects it. | Inactivity reaping plus a liveness check on the *transport*, and expired-session semantics (`404`) that force re-establishment rather than a silent hang. |
| Retrying into a dead holder | A command is replayed to a connection that is gone; a click happens twice. | Never replay. This repo already made that call: `tools/bridge.py` tracks `INFLIGHT` / `POLLER_CONNS` and `drop_stalled` closes a stalled poller on the caller's timeout, with "commands are deliberately not replayed: a retried click is worse than a reported failure" (AGENTS.md, 26 Nov). |

The bridge's existing `drop_stalled` is already the crash-detection primitive this needs. It
detects a half-open poller; it does not yet know *which lane* owned it, because nothing tells it.

## 5. Can a stdio server know its identity?

What the protocol actually passes: `_meta.io.modelcontextprotocol/clientInfo` (name + version) per
request, optional, **self-reported and unverified**, and explicitly not for behavioural or security
decisions. In the legacy handshake it arrived once, in `initialize`, at the same trust level.
Nothing about a pid, a cwd, or a lane is in the protocol on any transport.

What the server can observe about itself: its own `os.getpid()`, `os.getppid()` (the client
process that launched it), and `os.getcwd()`. That identifies a *process*, not a lane, and it is
unverified — whether every MCP client keeps a stable parent pid for the life of a session is
**UNVERIFIED**. Useful as a human-readable label in logs; useless as a lease key.

FastMCP 4.x (what `mcp_server.py` uses, per AGENTS.md) — which spec revision its Streamable HTTP
transport implements, and whether it exposes session ids at all: **UNVERIFIED**, matters only if
this moves off stdio.

---

## The tenancy model we should build

1. **One bridge, one browser, N lanes, and one explicit handle.** The bridge mints a `lane` id at
   connect and every tool call carries it back — never inferred from pid, cwd or `clientInfo`.
2. **The unit of isolation is the tab, not the browser.** A lane owns only tabs the extension
   opened for it (`ours:true`); a fresh tab is the default, and a shared tab is opt-in by name.
3. **Serialize per tab, run lanes in parallel.** One queue per tab with fair ordering, so a slow
   lane blocks only its own tab — no global lock anywhere.
4. **A tab is a lease with a TTL refreshed by each call.** On expiry, or on a failed call, the
   bridge closes that lane's tabs and frees them; it never replays the command.
5. **Expired handle means re-attach, not a hang.** Answer a stale `lane` id the way the legacy
   spec answers a dead session — an explicit error that forces re-establishment.

**The one design choice that decides everything else:** *where the tenant id comes from.* Because
the spec says a connection is not a session and `clientInfo` is unverified, the id must be a handle
the bridge mints and the caller passes — and once that is true, transport choice, queue shape,
lease TTL and crash reaping all follow from it. Get that wrong (key tenancy on the process or the
connection) and every other decision inherits the bug.
