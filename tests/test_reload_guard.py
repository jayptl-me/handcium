#!/usr/bin/env python3
"""A reload asked for while the browser is busy is refused, not queued.

Seen live 3 Dec 2026: `reload_extension` was sent while an `eval` on a frozen Dia tab was still
outstanding. The reload could not be delivered, the reply never came, and the worker came back
silent (`pollers: 0`). A queued reload is worthless: it sits behind the very command that is
blocking it. So the bridge refuses it, with one sentence that names the wait and the override.

    python3 tests/test_reload_guard.py
"""
from __future__ import annotations

import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from bridge_command import reload_refusal  # noqa: E402

failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


# The refusal
check("busy browser, plain reload", reload_refusal("reload_extension", 1) is not None, True)
msg = reload_refusal("reload_extension", 2)
check("the message counts the work", "2 command(s)" in (msg or ""), True)
check("the message names the wait", "/health shows inflight 0" in (msg or ""), True)
check("the message names the override", "force:true" in (msg or ""), True)

# The three ways past it
check("idle browser reloads", reload_refusal("reload_extension", 0), None)
check("an explicit force is the caller's call", reload_refusal("reload_extension", 3, True), None)
check("every other command is untouched", reload_refusal("status", 5), None)
check("every other command while busy", reload_refusal("eval", 1), None)
check("an unknown type is not our business", reload_refusal("", 9), None)

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - a busy browser refuses a reload, and force still works" if not failures
      else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
