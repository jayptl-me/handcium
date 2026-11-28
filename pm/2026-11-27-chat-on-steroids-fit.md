# Does "Chat on Steroids" fit inside dia-mcp? Research note, 27 Nov 2026

Status: research only. No code written, nothing installed, no account touched.
Question from Jay: integrate github.com/totec448-spec/chat-on-steroids into dia-mcp.

## What the two things actually are

| | dia-mcp (this repo) | Chat on Steroids (CoS) |
|---|---|---|
| Job | drive one live Dia tab over CDP for an agent | run ChatGPT as a local coding agent |
| Size | `mcp_server.py` 1,143 lines, `extension/background.js` 1,271, `tools/bridge.py` 302, `plainenglish.py` 1,339 | 176,003 lines of TS/JS across `src/` and `extension/` |
| Language / shell | Python + MV3 extension, stdio MCP server | Electron + TypeScript + Vite + its own browser host, PTY, worktrees, checkpoints |
| Native deps | none (stdlib bridge, one `fastmcp`) | `node-pty`, `sharp`, `koffi` (FFI), `tree-sitter`, QuickJS, xterm, CodeMirror |
| Upstream | `cafcecb`, MIT | v2.1.55, MIT, 5,224 stars, 679 forks, 44 open issues, pushed 2026-11-26 |
| Publishes | one connector, ~30 tools, same names as chrome-devtools-mcp | three connectors: Core (files/patch/terminal/agents), Desktop (screen, input), Plugins |

Sources: `mcp_server.py`, `extension/manifest.json`, `tools/bridge.py` here;
`package.json`, `docs/tool-surface.md`, `docs/setup.md` in the clone.

## Finding 1 — it is the wrong direction of dependency

CoS is not a library with a seam. It is an application: Electron main process, its own
browser host (`src/main/cos-browser/`), terminal, checkpoints, session store, three MCP
connectors, a renderer UI with pets and themes. Embedding it means shipping the app;
depending on it means publishing its MCP surface from our process, which it does not offer.

Both projects sit on the same mechanism — an MV3 extension over `chrome.debugger` talking to
a loopback HTTP bridge — but ours is a tool (one tab, one job) and theirs is a product
(conversations, workers, goals). "Integrate CoS into dia-mcp" is therefore really
"replace dia-mcp with CoS", then re-add dia-mcp's job.

## CORRECTION, same day — Jay's actual account, read live (27 Nov 2026)

I first wrote Finding 2 below from the help centre and secondary guides. Jay pushed back: he had
seen the custom-MCP option on his own account. **He was right and I was wrong.** Checked live in
his signed-in Dia, our own claimed tab, read-only, nothing created:

- `chatgpt.com/plugins` loads on his Plus account with an **Add** menu offering
  `Create plugin`, `Upload plugin archive`, **`Add custom MCP server`**.
- The form opens fully: Icon, Name, Description, **Connection = Server URL or Tunnel**,
  Authentication (OAuth / advanced), a risk notice reading "…including changing or deleting
  data", and the "I understand and want to continue" confirmation.

Proof: `/Users/jay/Development/.dia-captures/cos-plugins-add.png` and `cos-plugins-form.png`.
The dialog was closed without submitting; no connector exists.

**Lesson:** "not listed on a help page" is an absence of documentation, not a block. I reported
an inference as a fact. The account itself was one click away the whole time.

What is still genuinely unproven: whether a server connected this way on **Plus** gets *write*
tools or only read/fetch. The help centre says Pro is read/fetch only and does not mention Plus;
the form's own warning names changing and deleting data, which suggests writes are contemplated.
The only honest way to settle it is to connect one small tool server and call a write tool —
which is the first build step, not a research step.

## Finding 2 (superseded in part by the correction above) — the plan question

CoS's coding path is: ChatGPT calls tools on a local MCP server, reached over OpenAI's Secure
MCP Tunnel or a public URL (`docs/setup.md`, steps 4–6).

OpenAI's own help page (help.openai.com/en/articles/12584461, "Connecting custom MCP servers
in ChatGPT", updated ~30 days before 27 Nov 2026) states full MCP **including write actions**
for Business and Enterprise/Edu; Pro gets read and fetch only; Plus and Free are not listed.
Four independent write-ups dated 29 Oct – 23 Nov 2026 agree (peliqan, fastero, claudegpt.si,
pithlab, tempreon, interfere, alertmcp — all read the same help page).

Jay is on Plus (`pm/2026-11-26-where-we-stopped.md:61-65`: 100% off, renews ₹1,999 on
26 Dec 2026). On Plus, CoS most likely degrades to a chat box that can read but not write —
i.e. not a coding agent.

One door is not closed and not proved: the **ChatGPT desktop app** runs local STDIO MCP
servers through its Codex settings. OpenAI's page does not list plan limits for that path.
That is the only cheap thing worth checking before any decision, and it is a read of Jay's own
account and app, not a purchase.

Second order effect even if it works: CoS is explicit that ChatGPT usage and Codex usage share
one pot (`README.md`). Anything CoS spends is taken from the same quota the fleet's Codex work
uses.

## Finding 3 — the part that genuinely fits is small, and it is ours to build

dia-mcp already owns every primitive a "ask an AI website a question" feature needs:

- `claim {url}` / `release` — a tab the extension opened, refuses to close one of Jay's
  (`AGENTS.md`, "Tabs are owned")
- `act` with real mouse input, `type` / `editor_set`, `press`
- `wait_for` — returns the instant text appears, never sleeps and re-asks (measured 1280 ms)
- `batch` — a whole job in one call
- `guard()` in `plainenglish.py:430` — refuses `send`, `reply`, `message`, `post` before a
  snapshot is even taken; the only way past is `allow_outward` carrying Jay's reason

Missing is one command, not a runtime: fill the composer, send, wait until the answer stops
growing, return the text. A few hundred lines, one repo, one product, no new app, no new plan.
It works for any chat site — the same shape covers ChatGPT, Gemini, Claude and Grok — and it
gives every agent Jay runs a way to ask a paid model without an API key.

Two honest limits:

1. Driving a paid AI site by automation is the same class of terms question as the X read pass
   he already accepted, except this one is spend plus output extraction, not reading. It is a
   decision for him, not a clever argument.
2. `send` and `message` are exactly the words the existing guard refuses. An `ask` feature must
   therefore go through an explicit, recorded allow (his reason attached), never widen the guard
   for everyone.

## Options, as they stand

- **A — add "ask a chat site" to dia-mcp.** Small, fits, keeps one product. Recommended first step.
- **B — try CoS as its own app on a scratch repo.** Zero code, teaches the worker/goal/compact
  UX first-hand; cost is a security decision (unsigned beta, session recording always on, full
  terminal as Jay's user).
- **C — fork and embed.** Declined: 176k lines of TypeScript against a 1.1k-line Python server,
  a fast-moving upstream, and it duplicates the fleet.

Not yet decided: which of A/B/C, whether to look at Jay's own account, and where the code lives.
Those are the questions put to him on 27 Nov 2026.

## Superseded, 27 Nov 2026: T3 already is the MCP server

Jay asked for it to run through T3 Code, not a bespoke harness. Measured on his machine —
this replaces the whole "build a hands server" line above for the T3 route.

T3 Code ships an MCP server of its own:

- `/mcp` on the T3 server (`127.0.0.1:3773`), implemented in `src/mcp/McpHttpServer.ts`,
  with `OrchestratorMcpService`, `ThreadMetadataMcpService`, `WorktreeMcpService` and
  toolkits for orchestrator, thread, message, project, issues, pullRequests, preview,
  attachment, environment, theme, html, device, feedback.
- A full OAuth 2.0 authorization server for it: `/.well-known/oauth-authorization-server`
  publishes `/oauth/mcp/authorize`, `/oauth/mcp/token`, `/oauth/mcp/register` (dynamic client
  registration) and `/oauth/mcp/revoke`, with scopes `orchestration:read` and
  `orchestration:operate`.
- `/mcp` answers 401 with `www-authenticate: Bearer resource_metadata=".../.well-known/oauth-protected-resource/mcp"`
  — the RFC 9728 discovery header, so any compliant MCP client starts OAuth on its own.

His machine's T3 Connect relay (`prod-68754d0903b97ca2.t3coderelay.com`) is a transparent
public proxy to that server. Proved from another host: the relay serves a byte-identical
app build to `127.0.0.1:3773`, re-issues the OAuth metadata with itself as issuer, and passes
`/mcp` through (401 `invalid_mcp_credential`, not a relay-level refusal).

Registration returns 201 for a client with `redirect_uris: ["https://chatgpt.com/connector/oauth/callback"]`
and `token_endpoint_auth_method: none`. Authorization then 302s to
`https://app.t3.codes/approve-agent?…` — a T3 consent screen. Only `authorization_code` is
accepted, so a human approval is structurally required.

Consequence: the answer to "can the web chats be agents in my fleet and show up in T3" is yes,
with no new repo, no browser automation and no long-running process on the Mac. The unit of
work is a T3 thread, so visibility, usage accounting and cross-provider delegation are native.

