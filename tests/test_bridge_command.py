#!/usr/bin/env python3
"""The forwarder may not be told which command to run by its own arguments.

`{"type": name, **args}` let any caller override the type: a `status` call carrying
`{"type": "cdp"}` reached the bridge as a CDP command, and `{"type": "eval"}` as
arbitrary page JavaScript, neither of them offered as a tool. Standard library only, so
it runs anywhere:

    python3 tests/test_bridge_command.py
"""
from __future__ import annotations

import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

import bridge_command  # noqa: E402

ALLOWED = {"status", "click", "eval", "dom_send", "dom_type"}
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


cmd, err = bridge_command.build_command("status", {}, ALLOWED)
check("a plain call", (cmd, err), ({"type": "status"}, None))

cmd, err = bridge_command.build_command("click", {"selector": "#x"}, ALLOWED)
check("arguments survive", (cmd, err), ({"type": "click", "selector": "#x"}, None))

cmd, err = bridge_command.build_command("status", {"type": "dom_send", "tabId": 3}, ALLOWED)
check("a smuggled type builds nothing", cmd, None)
if not err or "type" not in err:
    failures.append(f"a smuggled type must say why, got {err!r}")

cmd, err = bridge_command.build_command("status", {"type": "eval", "expression": "1"}, ALLOWED)
check("eval cannot be smuggled through status", cmd, None)

cmd, err = bridge_command.build_command("status", {"type": "status"}, ALLOWED)
check("a duplicate of the real type is harmless", (cmd, err), ({"type": "status"}, None))

cmd, err = bridge_command.build_command("nope", {}, ALLOWED)
check("an unlisted tool builds nothing", cmd, None)
if not err:
    failures.append("an unlisted tool must say why")

cmd, err = bridge_command.build_command("status", {"timeout": 5}, ALLOWED)
check("timeout stays an argument the bridge never sees as type", (cmd, err), ({"type": "status"}, None))

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - one tool, one command type" if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
