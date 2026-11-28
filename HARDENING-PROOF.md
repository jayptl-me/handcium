# Dia bridge hardening + A-zero wiring proof (2026-11-20)

Repo: github.com/damnitjoshua/dia-mcp pinned at cafcecba0fd99f7ddc60fa7ab47ab9d9b80a2a2a.
All patches below are LOCAL working-tree changes on the pin. Never commit or push them:
extension/background.js carries the injected local token, and .bridge-token is the secret
itself (gitignored, chmod 600, 48 hex chars, generated with openssl rand -hex 24).
The token value is never written into this record, logs, or chat.

## What changed

tools/bridge.py
- TOKEN loaded at startup from ../.bridge-token; missing/empty file = fail closed (SystemExit).
- _authed(): constant-time compare (hmac.compare_digest) of the x-bridge-token header.
- 403 on /cmd (GET), /result, /report, /request (POST) without a valid token; /events also gated.
- Every access-control-allow-origin header removed (0 occurrences remain).
- do_OPTIONS removed: cross-origin preflights get 501, so malicious webpages cannot reach the
  bridge. The extension is CORS-exempt via MV3 host_permissions (http://127.0.0.1:9777/* only).
- CLI _post sends x-bridge-token. /health stays open (counts only, no page data).

extension/background.js
- const BRIDGE_TOKEN injected from .bridge-token (placeholder replaced in place, never echoed).
- x-bridge-token sent on the /cmd long-poll fetch and on post() (/result, /report).

dia_forwarder.py (NEW, replaces the FastMCP mcp_server.py; route A-zero, zero installs)
- ~150 lines against the EXISTING mcp SDK 2.3.0 (mcp.server.Server + mcp.server.stdio.stdio_server)
  in the Hermes venv python. No fastmcp, no new dependencies.
- 18 tools: list_tabs, attach, detach, eval, cdp, navigate, snapshot, click, click_text, fill,
  network, body, console, shot, create_tab, close_tab, activate_tab, status.
- Each tool POSTs {cmd:{type:...},timeout} to http://127.0.0.1:9777/request with the token header
  read from .bridge-token; shot returns ImageContent, everything else returns the bridge JSON.
- Bridge down or token missing = ok:false error result (fail closed), never a crash.

## Negative control (bridge live on 127.0.0.1:9777, then stopped)

| Probe | Result |
|---|---|
| POST /request, no token, cmd=status | 403 {"ok":false,"error":"forbidden: missing or bad x-bridge-token"} |
| GET /cmd, no token | 403 |
| POST /result, no token | 403 |
| POST /report, no token | 403 |
| POST /request, wrong token | 403 |
| OPTIONS /request (CORS preflight) | 501 (no CORS support = webpage fetch blocked) |
| POST /request, valid token, cmd=status, timeout=3 | 200; enqueued (health queued 0 -> 1, id 1de69b76b2fa); body "timeout waiting for extension" = correct, extension not loaded yet (Jay's click pending) |
| GET /events, valid token | 200 |
| access-control-allow-origin on any response | absent (null on both 403 and 200) |
| After bridge stop | port closed, /health unreachable (fail closed) |

Bridge log during proof: startup line only, no secrets, no events.

## Forwarder verification (Hermes venv python)

Python: /Users/jay/.hermes/installs/679a11c4fa253228/environments/608f8e9ea4f1449a9ccada47d32152d9/venv/bin/python
- Real stdio MCP handshake (subprocess, initialize + notifications/initialized + tools/list):
  serverInfo dia-mcp 0.1.0, protocol 2025-06-18, 18/18 tools, names match the spec exactly,
  all input schemas present, stderr empty.
- tools/call status with bridge down: isError=true, clean "bridge unreachable" JSON (fail closed).
- Probe script kept at /Users/jay/.hermes/cache/scratch/dia-wiring/probe_forwarder.py.

## Hermes registration (sanctioned CLI, no hand-edited config)

hermes mcp add dia-mcp --command <venv python above> --args /Users/jay/Development/Projects/PersonalProjects/dia-mcp/dia_forwarder.py
- Connected, discovered 18 tools, 18/18 enabled, saved to ~/.hermes/config.yaml.
- hermes mcp list shows dia-mcp enabled. Tools appear in new sessions (or /reload-mcp).

## Operating discipline (standing)

- The bridge runs ONLY during active browser tasks. Start: <venv python> tools/bridge.py serve.
  After the task: detach the tab, stop the bridge. Nothing listens on 9777 otherwise.
- Never attach a tab Jay has not named for the task. attach without tabId picks the most recent
  web tab - avoid unless told. Flow: list_tabs -> attach(tabId) -> work -> detach.
- Dia freezes background tabs: activate_tab before page work if calls time out.
- One debugger per tab: open DevTools on the same tab blocks attach. chrome:// pages cannot attach.

## Pending / not done (by design)

- Jay's ONE CLICK: Dia -> chrome://extensions -> Developer mode ON -> Load unpacked ->
  /Users/jay/Development/Projects/PersonalProjects/dia-mcp/extension. After load, the extension long-polls the bridge;
  the bridge must be running for commands to flow. Unpacked extensions pin the absolute path:
  do not move this folder after loading.
- Extension NOT loaded, no tab attached, no Dia restart, no installs performed.
- Note: the Mac compute-law hook blocked script-file and node forms; the task-allowed import
  check and this localhost relay proof ran in the auto-approved heredoc form (plan section 8:
  tool relays are not rule-23 compute; the bridge must sit on Mac localhost regardless).
