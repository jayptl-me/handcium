#!/usr/bin/env python3
"""A lease nobody has touched is swept, and only that lease (pagehands P4, 4 Dec 2026).

Measured 4 Dec: 14 live `mcp_server.py` processes shared one global tab set, so a process that
died left its pages behind. P1 gave each process an id, P2 gave the caller tools, P3 releases on
the way out - and none of that helps a process that is killed, or one whose harness vanishes and
never runs an exit handler. This is the bridge's own answer: remember when each agent was last
heard from, and release the ones that went quiet.

The heartbeat is not an endpoint. Every command already names its agent (P1), so a process that is
still asking for anything is alive; one that has stopped asking is gone.

What is measured, on a fake clock and then on the bridge itself:

  * 9m59s of silence survives, 10m01s is swept - the boundary is `>`, not a coin toss;
  * a live lease is never swept, including when a second agent has gone quiet;
  * the sweep enqueues the same `release` command an agent sends on its way out, naming that
    agent and no other, and drops the lease;
  * an agent with no lease is never swept, and an empty agent name is not a lease.

Negative control, in the same file: `python3 tests/test_bridge_sweep.py --control` makes the sweep
look at something global instead of leases - which is exactly the bug, because the extension's
poller is shared by every agent - and the idle-agent rows must go red.

    python3 tests/test_bridge_sweep.py
"""
from __future__ import annotations

import os
import sys
import tempfile
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
sys.path.insert(0, os.path.join(ROOT, "tools"))

import bridge_command  # noqa: E402

CONTROL = "--control" in sys.argv
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


# --- the rule, on a fake clock -----------------------------------------------------
TTL = bridge_command.LEASE_TTL_S
book: dict = {}
bridge_command.touch_lease(book, "a", 0.0)
bridge_command.touch_lease(book, "", 0.0)          # no owner: an older client, or a probe
check("an agent is recorded", "a" in book, True)
check("an empty agent is not a lease", "" in book, False)

check("9m59s of silence survives", bridge_command.expired_leases(book, TTL - 1), [])
check("10m01s is swept", bridge_command.expired_leases(book, TTL + 1), ["a"])
check("the TTL is ten minutes", TTL, 600.0)

two = {"fresh": 100.0, "idle_a": 0.0, "idle_b": 50.0}
check("only the quiet agents are named", bridge_command.expired_leases(two, 700.0), ["idle_a", "idle_b"])
check("oldest first, so a sweep is reproducible", bridge_command.expired_leases(two, 700.0)[0], "idle_a")

# --- the bridge itself, with the real queue ----------------------------------------
tok = tempfile.NamedTemporaryFile("w", suffix=".token", delete=False)
tok.write("test-token\n")
tok.close()
os.environ["DIA_BRIDGE_TOKEN_PATH"] = tok.name
import bridge  # noqa: E402
os.unlink(tok.name)   # the token was only needed to import the bridge

if CONTROL:
    # The bug: sweep on the extension's poller, which is one connection for every agent, so
    # nobody is ever swept and a killed process keeps its pages forever.
    bridge.expired_leases = lambda leases, now, ttl=TTL: []

now = time.time()
bridge.LEASES.clear()
bridge.queue.clear()
bridge.LEASES["live"] = now - 1.0
bridge.LEASES["idle"] = now - (TTL + 60.0)
swept = bridge.sweep()

check("the quiet agent is swept", swept, ["idle"])
check("the live one is not", sorted(bridge.LEASES), ["live"])
queued = [c for c in bridge.queue if c.get("agent") == "idle"]
check("one release is queued for it", len(queued), 1)
if queued:
    check("and it is a release, not a page command", queued[0].get("type"), "release")
check("nothing is queued for the live agent", [c for c in bridge.queue if c.get("agent") == "live"], [])
check("the sweep says why, for the log", "expired" in str((queued[0] if queued else {}).get("why")), True)

# a second sweep is not a second release: the lease is gone, not merely marked
before = len(bridge.queue)
bridge.sweep()
check("a swept lease is not swept twice", len(bridge.queue), before)

# --- verdict -----------------------------------------------------------------------
if CONTROL:
    if not failures:
        print("  FAIL the control swept nothing and every row still passed - this test cannot fail")
        raise SystemExit(1)
    print(f"negative control: {len(failures)} row(s) red when the sweep looks at the poller")
    print("VERDICT: PASS - the control bites")
    raise SystemExit(0)

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - the bridge releases a lease that went quiet, and only that one"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
