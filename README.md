# HANDCIUM

**Browser automation and web-chat agent tooling for your existing Chromium-based browser session.**

One Go binary, three faces:

- an **MCP server** (`handcium serve`) that lets any
  agent read pages, click, type, and inspect network and console traffic in your live
  browser tabs, with your existing session;
- a **local bridge** (`handcium bridge serve`) between that server and the browser
  extension, on `127.0.0.1:9777`, token-guarded;
- **HANDCIUM the agent** (`handcium agent`), an ACP server for T3 Code that drives web
  chats (ChatGPT, Claude, Mistral Vibe Work, Gemini) in browser tabs and answers in T3,
  with per-site model pickers and honest switch reporting.

Handcium includes the binary, MCP server, browser extension, and ACP agent.

```
your agent ──MCP──► handcium serve ──HTTP+token──► bridge (127.0.0.1:9777)
                                                      │
                                    Handcium extension (loaded unpacked, yours to load once)
                                                      │
                                              chrome.debugger ──► your browser tab
```

The browser is never launched or restarted by the extension-based bridge.

## Requirements

| | |
|---|---|
| System | macOS, Windows, or Linux |
| Browser | A Chromium-based browser supporting the required Manifest V3 and debugger APIs, already open with the extension loaded. Individual browsers require validation. |
| Go | 1.26 or newer, only to build |
| Agent | any MCP client (OpenCode/T3, Codex, Claude Code, Hermes, Cursor, Zed, …), or T3 Code for the ACP face |

## Quick start

If downloading a release bundle, verify the accompanying SHA-256 checksum,
extract the whole folder, and run its executable from that folder. Use
`./handcium` (Windows: `.\handcium.exe`) in place of `./bin/handcium` in the
steps below. Keep the extension and executable together; the token files
are created locally, never distributed.

Build from a checkout using Go 1.26 or later:

```sh
mkdir -p bin
go build -o bin/handcium ./cmd/handcium
./bin/handcium setup --check
./bin/handcium rotate-token --apply
./bin/handcium bridge serve
```

On Windows use PowerShell, create `bin`, build with `-o bin/handcium.exe`,
and invoke `.\bin\handcium.exe`. Keep the bridge running.

1. In a separate browser profile for testing, open the extensions page
   (`chrome://extensions` in Chrome), enable Developer mode and load the
   checkout's `extension/` folder as an unpacked extension.
2. Run `./bin/handcium register --list` to see detected clients. Use
   `register --check` to inspect existing configuration and `setup --check`
   before choosing to run `setup`, which can modify multiple harness configs.
3. Register the MCP server using the absolute binary path below. Verify the
   bridge with `register --doctor` and `selftest`, then use a test tab.

The token is generated locally into `.bridge-token` and
`extension/bridge-token.txt`. Never print, commit or share either file.
If you rotate the token, restart the bridge and reload the extension.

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
because some browsers freeze background tabs. Claim a page with `dia_claim`; call
`dia_close_session` when finished. Name your tab on every command that is about a tab:
Browsers may run more than one extension service worker, and an unnamed command is driven by
whichever worker touched a tab last. Open your own tab, never assume "page 1".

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

## Release validation

[CI](https://github.com/jayptl-me/handcium/actions) tests Go on Linux, macOS,
and Windows and runs the extension fixture tests. Successful CI builds
produce OS/architecture-specific zip bundles and SHA-256 checksums.
A bundle is not a published stable release. After the maintainer verifies the
release gates and tags a main-branch commit with the manifest version, the
release workflow repeats CI and prepares a draft with six checksummed archives.
Publication is a separate manual step. See the [changelog](CHANGELOG.md)
and test with a dedicated browser profile before using a real session.

## Layout

- `cmd/handcium/` — the one binary and its wiring adapters
- `internal/mcpserver/` — the 39 MCP tools
- `internal/bridge/`, `internal/bridgecommand/`, `internal/lease/` — bridge, wire rules, tab ownership
- `internal/plainenglish/` — "click the Continue button" resolved without a model in the common case
- `internal/setuptools/` — setup, registration, token rotation, selftest
- `handcium/` — the agent: `agent` (ACP), `turn`, `loop`, `sites`, `models`, `tabdriver`, `hands`, `core`
- `extension/` — the Handcium browser extension (JavaScript, loaded unpacked)

## Security and support

Handcium can control real browser sessions and inspect sensitive page data.
Only connect trusted agents and use a dedicated profile for testing. Review
file access, messages, uploads and other side effects before authorizing them.
The bridge is designed for local loopback use; do not expose it as a remote service.
See [SECURITY.md](SECURITY.md) for the trust boundary and reporting guidance.

Use [Issues](https://github.com/jayptl-me/handcium/issues) for reproducible bugs
and feature requests. Contributions are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md).

## Development

```bash
go vet ./...
go test ./...
bun test tests/
```

Tests are offline by design: fakes stand in for the bridge, the extension, and the web
pages. Live browser behavior must be verified on each claimed browser using controlled test tabs; remove only test artifacts created by verification.

## Licence

Handcium is maintained by Jay Patel. Licensed under MIT; inherited copyright and license notices are preserved in [LICENSE](LICENSE).
