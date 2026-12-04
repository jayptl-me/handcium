# Retired 2026-12-04

Retired, never deleted: kept byte-for-byte so a reader can see what was written.

- `dia_forwarder.py` — a second stdio MCP server (343 lines, its own 18-tool list, POSTing each
  tool call to the bridge) written 22 Nov 2026 as "route A-zero"; retired 2026-12-04 because
  unwired since 22 Nov and `mcp_server.py` is the one server; its behaviour now lives in
  `mcp_server.py`, and its one useful guard (every `dom_*` command the extension answers is
  reachable) lives in `tests/test_dom_actions_cover_extension.py` against `mcp_server.dia_dom`.
