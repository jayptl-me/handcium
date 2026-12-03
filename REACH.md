# How this reaches another agent, and a future one

Short version: **the thing is one local service plus one browser extension, and every agent gets its
own server in front of it.** Nothing is copied per agent, nothing is configured per agent beyond one
entry in the harness's MCP list — and any number of agents can drive it at the same time, each in
its own tab.

## What the pieces are

| piece | where | who starts it |
|---|---|---|
| The bridge | `tools/bridge.py serve`, launch agent `me.jayptl.dia-bridge` (the label your install used will differ), `127.0.0.1:9777`, token in `.bridge-token` | macOS, at login, and it stays up |
| The extension | `extension/` loaded unpacked in **the Dia you are already signed into** | you, once |
| A server per agent | `mcp_server.py` over stdio | the agent's harness, when the session opens |
| The chat harness | a separate, private repo with its own `mcp.py`, `turn.py` | the probes, and the web-brain loop |

The bridge is shared and the extension is shared. **Only the server is per session**, which is why
ten sessions can be open and none of them can take another's tab.

## Way 1 — any harness that speaks MCP (this is how a new agent reaches it)

One entry, absolute paths, no arguments, no environment:

```json
{
  "mcp": {
    "servers": {
      "dia": {
        "type": "local",
        "command": [
          "/path/to/dia-mcp/.venv/bin/python",
          "/path/to/dia-mcp/mcp_server.py"
        ]
      }
    }
  }
}
```

- **OpenCode / T3**: already registered in `~/.config/opencode/opencode.jsonc` under `mcp.servers.dia`,
  so every T3 session gets the `dia` tools with nothing to do.
- **Codex**: `[mcp_servers.dia]` with the same `command`. **Claude**: the same block under
  `mcpServers` in its own settings. Neither has it today; registering one is your call, not an
  agent's.
- A harness that only knows **one** server can still reach it: the same file, one server, many tabs.

## Way 2 — code, no MCP

The bridge is a plain local HTTP service. `POST /request` with `x-bridge-token` and
`{"cmd": {...}, "timeout": n}`; the response is `{"ok": true, "result": ...}`. The token is
`.bridge-token` in this folder — read it, never print it. Commands are the `case` labels in
`extension/background.js` (`list_tabs`, `claim`, `create_tab`, `eval`, `cdp`, `dom_read`, `tab_go`,
`ensure_window`, `tidy_windows`, …).

**Name your tab on every command that is about a tab.** Dia runs more than one service worker and
the bridge gives each command to whichever worker polls first; a command with no `tabId` is driven
by that worker's last attachment. That was a real cross-session read on 3 Dec 2026 and it is why
`mcp_server.py` now adds the tab itself. Rule of thumb: **open your own tab, never "page 1"**.

## Way 3 — the chat harness in this org

This repo drives a tab and stops there. Turning that into a conversation with a web chat — one window,
claiming a tab, typing, waiting for the page's own witness, cleaning up — lives in a separate private
repo, which is also where the guards and research notes cited below live; they are named here because
this repo's rules came from them, not because they ship here.

`turn.py` there: `Conversation.open()` gets the one agent window and claims a tab,
`turn.send(...)` types and waits for the page's own witness, `close()` deletes the tab and tidies
the window. Sites live in `sites.py`.

## Which harnesses on this Mac can reach it (surveyed 3 Dec 2026)

Every harness below can spawn a local stdio server, so the same one block connects it. What differs is
only where the block goes — and whether the shape has been written down for that file.

| harness | where the block goes | shape | `dia` today |
|---|---|---|---|
| **OpenCode / T3** | `~/.config/opencode/opencode.jsonc` → `mcp.servers` | `{"type":"local","command":[…]}` | **registered** — every T3 session has it |
| **Codex** | `~/.codex/config.toml` → `[mcp_servers.dia]` | `command = "…python"`, `args = ["…mcp_server.py"]` | **registered 3 Dec** — `codex mcp list` shows it `enabled` |
| **Claude Code** | `~/.claude.json` → top-level `mcpServers` (9 servers there now; no `claude` binary on PATH, so the file was edited directly) | same `command`/`args` | **registered 3 Dec** |
| **Cursor** | `~/.cursor/mcp.json` → `mcpServers` | same `command`/`args` | only `arms` |
| **Kilo** | `~/.config/kilo/kilo.jsonc` → `mcp` | OpenCode's shape (`type`,`command`), JSONC — insert textually so comments survive | **registered 3 Dec** |
| **Zed** | `~/.config/zed/settings.json` → `context_servers` | `{"command":{"path":…,"args":[…]}}` | not registered |
| **Muse** | `~/.config/muse/settings.json` → `mcpServers` | entries carry a `mode`; the stdio mode's keys must be read from Muse's own docs before writing | only `arms` (remote) |
| **Vibe** | `~/.vibe/config.toml` → `[[mcp_servers]]` | table array: `name`, `transport`, then command/args for stdio | only a remote `arms` |
| **Hermes** | `hermes mcp add dia --connect-timeout 60 --command <python> --args <server>` (writes its own config file) | its own CLI; it connects, lists the tools and asks which to enable | **registered 3 Dec** — connected and found **35/35 tools**; a running session needs `/reload-mcp` or a new session |
| **Sixth** | `~/.config/sixth/mcp_config.json` → `mcpServers` | `command`/`args` | only `pixellab` |
| **Devin** | `~/.config/devin/mcp_config.json` | remote-oriented (`arms`, `yarda`) — whether a local command runs from Devin's side is unproved | no `dia` |
| **Goose** | `~/.config/goose` — no config file yet | extensions | nothing |
| **Antigravity** | `~/.gemini/config/mcp_config.json` (docs: shared by App, IDE and CLI; file was **empty**), plus the app-written `~/.gemini/antigravity/mcp_config.json` | `mcpServers` → `command`, `args`, `cwd`, `timeoutSeconds` | **registered 3 Dec in both** — the docs name the central file, the older app copy was written on 18 Nov, so both carry it |
| Claude Desktop | `~/Library/Application Support/Claude/claude_desktop_config.json` | holds only `preferences` today | nothing |

**The registrar exists (3 Dec): `tools/register.py`.** One command instead of a hand edit per harness:

```bash
.venv/bin/python tools/register.py --list            # every shape, and which file it lands in
.venv/bin/python tools/register.py --check           # what is registered here, and what is missing
.venv/bin/python tools/register.py --doctor          # interpreter, bridge, extension, harnesses
.venv/bin/python tools/register.py --write codex     # backup, parse-check, atomic replace
.venv/bin/python tools/register.py --write zed --force-unproved   # shapes marked unproved
```

It refuses to write a file that would no longer parse, keeps a backup beside it, and **refuses an
interpreter that cannot `import fastmcp`** — the mistake the old README caused by naming a bare
`pip install`. `--check` reproduced the five hand registrations below on the first run.

`codex mcp list` prints `Unsupported` in the **Auth** column for every stdio server on this Mac,
OpenAI's own bundled `codex_app` and `node_repl` included, and `OAuth`/`Bearer token` for the two
remote ones. It is that column's word for "a local process has no auth", not a fault in our entry.

Still the rule for anything the registrar does not know: **copy the block from this file, point it at
`PersonalProjects/dia-mcp/mcp_server.py`, and never at a copy.**

## What a future agent must know before its first call

1. **Health first**: `curl -s http://127.0.0.1:9777/health` → `{"ok":true,...}`. `last_poll_seconds_ago`
   over ~30 means the extension's worker is parked; `status` wakes it.
2. **One window per harness, reused** (`ensure_window` + `claim`). `new_window` refuses a second one
   unless `force:true`. 34 empty windows on your own machine came from one window per chat.
3. **`Another debugger is already attached` is us**, not a foreign extension: the debugger attaches
   per tab for the whole extension while the attachment map is per worker. `attach()` adopts it.
4. **Chats you create, you delete** — a chat left behind is residue on your own account.
5. **A click is not a send.** Report ok only on a page witness (composer cleared, URL moved, stop
   control up).
6. **The Mac does not compute.** The bridge is a local socket; probes that render, build or grade go
   to a second machine over ssh.

## How the next agent finds this without being told

- `AGENTS.md` in this folder (read automatically by agents that work in the repo) — traps and rules.
- `README.md` — what it is and how to install it.
- **This file** — the wiring: which piece runs where, and the one config line that connects a harness.
- The private repo's `AGENTS.md` — the browser-side rules (window, tab, residues) and the guards to run.
- The guards themselves, which are the real documentation because they fail when a rule is broken:
  three probes there: two sessions on two tabs, a window loop, and the sweep's cap.

## What was written on 3 Dec 2026 (the exact entries)

Codex, `~/.codex/config.toml`:

```toml
[mcp_servers.dia]
command = "/path/to/dia-mcp/.venv/bin/python"
args = ["/path/to/dia-mcp/mcp_server.py"]
```

Claude Code (`~/.claude.json` → `mcpServers`), Kilo (`~/.config/kilo/kilo.jsonc` → `mcp`),
Antigravity (`mcpServers` in `~/.gemini/config/mcp_config.json` and
`~/.gemini/antigravity/mcp_config.json`) all take the same two values, `command` = the venv python
and `args` = `["…/mcp_server.py"]`; Kilo spells the transport `"type": "local"`. Hermes was written by
its own CLI, not by hand:

```
hermes mcp add dia --connect-timeout 60 \
  --command /path/to/dia-mcp/.venv/bin/python \
  --args /path/to/dia-mcp/mcp_server.py
```

Every write made a backup beside the file (`*.bak-dia-20261202-2130`). The command line itself is
proved by Hermes, which connected and listed **35 tools**; the other four were checked to parse and,
for Codex, `codex mcp list` shows `dia` as `enabled`.
