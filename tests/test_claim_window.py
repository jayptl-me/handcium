#!/usr/bin/env python3
"""One shared window by default, and each lease still its own (pagehands P5, 4 Dec 2026).

WHY: `dia_claim` sent `{"type": "claim"}` with **no window id**. The extension's claim calls
`chrome.tabs.create` with whatever window id it is given, and with none the browser picks -
measured 4 Dec: the tab lands in whichever window is in front, which can be Jay's own, and two
servers each ended up with a window of their own. That is the 32-window leak one layer over, and
it also means two agents cannot be watched side by side.

The fix is in the server, not the extension, so the probes' legacy path is untouched: ask for the
window we already own first, then claim into it.

What is measured, with the bridge stubbed:

  * `dia_claim` asks `ensure_window` FIRST, and the claim carries that window id;
  * two claims against the same shared window both name it, so the extension places the tabs
    side by side instead of in two windows;
  * the id goes on the wire as an int, not a string a strict compare would miss;
  * when the extension answers `ensure_window` with nothing, the claim still goes out - the old
    behaviour is the fallback, never a crash and never a blocked claim;
  * `dia_claim(tab_id=...)` never asks for a window: attaching to a page of ours does not move it.

Negative control, in the same file: `--control` runs the claim body as it was before P5 - no
`ensure_window`, no window id - and the shared-window rows must go red, because that IS the bug.

    .venv/bin/python tests/test_claim_window.py
    .venv/bin/python tests/test_claim_window.py --control
"""
from __future__ import annotations

import importlib.util
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SERVER = os.path.join(ROOT, "mcp_server.py")

_spec = importlib.util.spec_from_file_location("dia_server_claim_window", SERVER)
assert _spec is not None and _spec.loader is not None
server = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(server)

CONTROL = "--control" in sys.argv
failures: list[str] = []


def check(label: str, got, want) -> None:
    if got != want:
        failures.append(f"{label}: got {got!r}, want {want!r}")


class Recorder:
    """Stands in for `_call`: records every command, answers from a table."""

    def __init__(self, replies: dict | None = None):
        self.cmds: list[dict] = []
        self.replies = replies or {}

    def __call__(self, cmd, timeout=None):
        self.cmds.append(dict(cmd))
        return self.replies.get(cmd.get("type"))

    def types(self) -> list[str]:
        return [c.get("type") for c in self.cmds]


class Patched:
    NAMES = ("_call", "_state")

    def __init__(self, recorder: Recorder):
        self.recorder = recorder
        self.saved: dict = {}

    def __enter__(self):
        for name in self.NAMES:
            self.saved[name] = getattr(server, name)
        server._call = self.recorder
        server._state = {"attached_tab": None, "current": None}
        return self

    def __exit__(self, *exc):
        for name, value in self.saved.items():
            setattr(server, name, value)
        return False


def claim_now(url: str) -> tuple[list[dict], dict]:
    """The shipped path: `dia_claim` with a url and no tab id."""
    rec = Recorder({"ensure_window": {"windowId": 42, "reused": True},
                    "claim": {"tabId": 77, "windowId": 42}})
    with Patched(rec):
        out = server.dia_claim(url=url)
    return rec.cmds, out


def claim_before_p5(url: str) -> tuple[list[dict], dict]:
    """Exactly the body of `dia_claim` before P5, for the control to run.

    It is deliberately a copy of the old code rather than a flag inside the server: the control
    must exercise the bug, and a flag would let the shipped path and the control drift apart.
    """
    rec = Recorder({"claim": {"tabId": 77, "windowId": 42}})
    with Patched(rec):
        cmd = {"type": "claim", "active": False, "url": url}
        opened = server._call(cmd, timeout=30) or {}
        landed = int(opened.get("tabId") or 0)
        server._state["attached_tab"] = landed
        out = {"tabId": landed, "windowId": opened.get("windowId")}
    return rec.cmds, out


# --- the rows ---------------------------------------------------------------------
claim = claim_before_p5 if CONTROL else claim_now
cmds, out = claim("https://example.com/a")

check("the shared window is asked for first", cmds[0].get("type") if cmds else None, "ensure_window")
check("then one claim, not a window per page", [c.get("type") for c in cmds],
      ["ensure_window", "claim"])
claim_cmd = next((c for c in cmds if c.get("type") == "claim"), {})
check("the claim names the window we already own", claim_cmd.get("windowId"), 42)
check("the id is an int, not a string a compare would miss",
      isinstance(claim_cmd.get("windowId"), int), True)
check("the caller still gets where it landed", out, {"tabId": 77, "windowId": 42})
check("the agent's page never takes Jay's screen", claim_cmd.get("active"), False)
check("the url survives the extra round trip", claim_cmd.get("url"), "https://example.com/a")

# two servers, one window: both name 42, so the tabs land side by side
cmds_b, out_b = claim("https://example.com/b")
claim_b = next((c for c in cmds_b if c.get("type") == "claim"), {})
check("a second server claims into the SAME window", claim_b.get("windowId"), 42)
check("two claims, one window id", sorted({c.get("windowId") for c in cmds_b + cmds
                                           if c.get("type") == "claim"}), [42])

# the graceful path: no window yet (or a refusal) must not block the claim
rec_empty = Recorder({"claim": {"tabId": 9, "windowId": None}})
with Patched(rec_empty):
    out_empty = server.dia_claim(url="https://example.com/c")
empty_claim = next((c for c in rec_empty.cmds if c.get("type") == "claim"), {})
check("no shared window still claims", empty_claim.get("type"), "claim")
check("and sends no window id rather than a guess", "windowId" in empty_claim, False)
check("a claim with no window id still reports its tab", out_empty.get("tabId"), 9)

# attaching to a page of ours must not ask for, or move, a window
rec_att = Recorder({"attach": {"tabId": 5}, "list_tabs": [{"tabId": 5, "windowId": 8}]})
with Patched(rec_att):
    out_att = server.dia_claim(tab_id=5)
check("attaching never asks for a window", rec_att.types(), ["attach", "list_tabs"])
check("and reports the window it found", out_att, {"tabId": 5, "windowId": 8})

# --- verdict ----------------------------------------------------------------------
if CONTROL:
    if not failures:
        print("  FAIL the control reused the window and every row still passed - this test cannot fail")
        raise SystemExit(1)
    print(f"negative control: {len(failures)} row(s) red when the claim picks its own window")
    print("VERDICT: PASS - the control bites")
    raise SystemExit(0)

for line in failures:
    print("  FAIL", line)
print("VERDICT:", "PASS - a claim lands in the one shared window, and each lease names its own"
      if not failures else f"FAIL - {len(failures)} case(s)")
raise SystemExit(0 if not failures else 1)
