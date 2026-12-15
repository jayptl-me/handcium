# HANDCIUM

**Drive the Dia browser you already have open, and talk to web AI chats through it.**

One Go binary, three faces:

- an **MCP server** (`handcium serve`) that lets any
  agent read pages, click, type, and inspect network and console traffic in your live
  Dia tabs, with your logins and your session;
- a **local bridge** (`handcium bridge serve`) between that server and the Dia
  extension, on `127.0.0.1:9777`, token-guarded;
- **HANDCIUM the agent** (`handcium agent`), an ACP server for T3 Code that drives web
  chats (ChatGPT, Claude, Mistral Vibe Work, Gemini) in Dia tabs and answers in T3,
  with per-site model pickers and honest switch reporting.

HANDCIUM (Jay's pick) covers the whole product: the binary, the MCP server, and
the Dia extension are all named Handcium.

```
your agent ──MCP──► handcium serve ──HTTP+token──► bridge (127.0.0.1:9777)
                                                      │
                                    Dia extension (loaded unpacked, yours to load once)
                                                      │
                                              chrome.debugger ──► your Dia tab
```

The browser is never launched or restarted. Dia stays exactly as it is.

## Requirements

| | |
|---|---|
| System | macOS, Windows, or Linux |
| Browser | Dia 1.56 or newer, already open, with the extension loaded |
| Go | 1.27.5 or newer, only to build |
| Agent | any MCP client (OpenCode/T3, Codex, Claude Code, Hermes, Cursor, Zed, …), or T3 Code for the ACP face |

## Build and run

```bash
go build -o handcium ./cmd/handcium
./handcium bridge serve   # leave running; the extension polls it
./handcium serve          # the MCP server on stdio (what harnesses start)
```

Load `extension/` unpacked once at `chrome://extensions` (Developer mode). The bridge
token lives in `.bridge-token` next to the binary's repo; read it, never print it.
`./handcium setup` wires that up and registers the `dia` entry in every harness it
finds; `./handcium register --list` shows what it would do, `--check` verifies, and
`./handcium selftest` runs the 18-point health check.

One MCP entry per harness, nothing else to configure:

```json
{
  "mcpServers": {
    "dia": { "command": "/path/to/handcium", "args": ["serve"] }
  }
}
```

Tool names, `pageId` routing, and `uid` element references follow chrome-devtools-mcp:
start with `list_pages`, then `take_snapshot` to get uids. Page calls focus the tab,
because Dia freezes background tabs. Claim a page with `dia_claim`; call
`dia_close_session` when finished. Name your tab on every command that is about a tab:
Dia runs more than one extension service worker, and an unnamed command is driven by
whichever worker touched a tab last. Open your own tab, never assume "page 1".

## Dia bridge operations and isolation

Run one loopback bridge for all MCP/ACP clients. A listening Handcium process is expected, not a collision. **Each scoped client leases its own helper window (cap 2 per worker); a third helper waits for a release.** See [Dia bridge operations](DIA-BRIDGE-OPERATIONS.md) for checks, isolation limits, and the fixture plan.

## HANDCIUM in T3 Code

Register one ACP provider whose command is `handcium` with args `["agent"]`. Picking
HANDCIUM in T3 and then a model in the composer drives that site's web chat. Rules an
agent using it needs:

- The model list follows the session's site (`DIA_SITE` env on the instance, else the
  session's stored site, else ChatGPT). Catalogs: ChatGPT (default `auto`), Claude
  (default `sonnet-5-5`; Fable/Opus rows are locked on Free accounts and the switch
  refuses them honestly), Mistral (default `fast`), Gemini (default `auto`).
- The switch clicks the page's own picker and re-reads the page. `truth: "page"` is the
  only confirmed switch; anything else is `recorded_only` with the reason.
- The Effort option (quick/standard/thorough) only changes how long HANDCIUM waits for
  a slow page. It does not move the page's own effort slider.
- Catalog edits in `handcium/models` take effect on the next turn. Never edit T3's
  probe cache file by hand; reopen the provider to force a re-probe.

Usage detail lives in `handcium/models` and `handcium/sites` in this repo; the agent
contract is the ACP session/new catalogs themselves.

## Subcommands

| Command | What it does |
|---|---|
| `handcium serve` | MCP server over stdio |
| `handcium bridge serve` | the local bridge on 127.0.0.1:9777 |
| `handcium agent` | HANDCIUM ACP agent over stdio |
| `handcium hands` | tools server the web brain calls |
| `handcium setup` | install steps + register into every harness found |
| `handcium register` | the `dia` entry in harness configs (`--list`, `--check`, `--doctor`, `--write`) |
| `handcium rotate-token` | rotate the bridge token on both copies |
| `handcium selftest` | 18-point health check |

## Layout

- `cmd/handcium/` — the one binary and its wiring adapters
- `internal/mcpserver/` — the 39 MCP tools
- `internal/bridge/`, `internal/bridgecommand/`, `internal/lease/` — bridge, wire rules, tab ownership
- `internal/plainenglish/` — "click the Continue button" resolved without a model in the common case
- `internal/setuptools/` — setup, registration, token rotation, selftest
- `handcium/` — the agent: `agent` (ACP), `turn`, `loop`, `sites`, `models`, `tabdriver`, `hands`, `core`
- `extension/` — the Dia extension (JavaScript, loaded unpacked)

## Development

```bash
go vet ./...
go test ./...
```

Tests are offline by design: fakes stand in for the bridge, the extension, and the web
pages. Live Dia behaviour is proved by driving real tabs sparingly and deleting the
probe chats afterwards.

## Licence

MIT. Author: Joshua Chew Jay Han. Repo: https://github.com/jayptl-me/handcium
