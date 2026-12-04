"""One server process, one identity, carried on every command it sends (4 Dec 2026, pagehands P1).

Measured on this Mac: 14 live `mcp_server.py` processes share one global `ownedTabs` set in the
extension, so a `release` closes every agent's tabs. `extension/owners.js` is where a tab records
who claimed it; this is the identity it reads. Every process mints `AGENT_ID` once at import and
`stamp()` puts it on each bridge command, so a page call, `status`, `health` and a wake all name
the same caller.

Standard library only, so the test runs without FastMCP: tests/test_agent_lease.py
"""
from __future__ import annotations

from uuid import uuid4


def new_agent_id() -> str:
    """A short, opaque name for one process. 12 hex characters: no dashes, no guessing at a host."""
    return uuid4().hex[:12]


def stamp(cmd: dict, agent: str) -> dict:
    """The same command with `agent` set, as a copy.

    Never mutates the caller's dict (the same command object is retried, and a caller may read it
    back), and never overwrites an agent that is already there - a command that names its own
    caller is not ours to rename.
    """
    if cmd.get("agent"):
        return {**cmd}
    return {**cmd, "agent": agent}


# This process's identity, for its whole life. It is deliberately not persisted: an id dies with
# its process, and a stored one would let a new process release a tab it never opened.
AGENT_ID = new_agent_id()
