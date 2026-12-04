#!/usr/bin/env python3
"""One server process, one identity, on every command it sends (4 Dec 2026, pagehands P1).

Measured today: 14 live `mcp_server.py` processes share one global `ownedTabs` set in the
extension, so a `release` closes every agent's tabs. The extension side is `extension/owners.js`
and the identity it reads is carried here: the server mints `AGENT_ID` once at import and
`stamp()` puts it on every bridge command, so `status`, `health`, a wake and a page call all
name the same caller.

Standard library only, so the case runs without FastMCP installed:

    python3 tests/test_agent_lease.py
"""
from __future__ import annotations

import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

import agent_lease  # noqa: E402

SERVER = os.path.join(ROOT, "mcp_server.py")
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


# --- stamp copies, and never mutates the caller's dict ------------------------------
sent = {"type": "claim", "url": "https://example.com/"}
out = agent_lease.stamp(sent, "abc123def456")
check("stamp adds the agent", out.get("agent"), "abc123def456")
check("stamp copies the command", out.get("type"), "claim")
check("stamp does not mutate its input", sent, {"type": "claim", "url": "https://example.com/"})
if out is sent:
    failures.append("stamp must return a new dict, not the one it was given")

# --- an agent already on the command is never overwritten --------------------------
already = {"type": "status", "agent": "someone-else"}
check("stamp keeps an agent that is already there", agent_lease.stamp(already, "abc123def456").get("agent"),
      "someone-else")
check("that command is also not mutated", already, {"type": "status", "agent": "someone-else"})
already_copy = agent_lease.stamp(already, "abc123def456")
if already_copy is already:
    failures.append("stamp must copy even when it changes nothing")

# --- the id itself -----------------------------------------------------------------
one = agent_lease.new_agent_id()
two = agent_lease.new_agent_id()
check("an id is 12 hex characters", bool(re.fullmatch(r"[0-9a-f]{12}", one)), True)
if one == two:
    failures.append(f"two ids must differ, both were {one!r}")
check("the module has one id for the process", bool(re.fullmatch(r"[0-9a-f]{12}", agent_lease.AGENT_ID)), True)

# --- the wiring: the server imports it and stamps in the function that sends -------
with open(SERVER, encoding="utf-8") as fh:
    source = fh.read()

if "from agent_lease import" not in source:
    failures.append("mcp_server.py must import agent_lease")

# `_bridge` is the one function that serialises a command to the bridge: every page call,
# `status`, `health` and the wake path goes through it, so stamping there cannot be missed.
match = re.search(r"^def _bridge\(.*?(?=^def |\Z)", source, re.S | re.M)
if not match:
    failures.append("mcp_server.py has no def _bridge(...) to stamp in")
elif "AGENT_ID" not in match.group(0):
    failures.append("_bridge must pass AGENT_ID when it builds the payload")

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - one process, one agent id on every command"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
