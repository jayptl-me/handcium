"""A dying server process gives its own lease back (pagehands P3, 4 Dec 2026).

The plan's rule, from `research/2026-12-04/pagehands-plan.md`: *release is the server's job, not
the agent's.* An instruction an agent must remember is not a fix, so a process that is killed,
crashed or simply shut down at the end of a harness session still has to hand its tabs back.

Two things are deliberately small here:

  * the deadline - a short one, with the release attempted inside it and the exit going ahead
    regardless, because a bridge that is already gone must not hang a dying process;
  * the surface - one command, naming this process's own agent id and nothing else, so a server
    can only ever give back what it claimed (`extension/owners.js` is the owner map).

Nothing here decides *what* may be released: the extension does, from the id. This module only
makes sure the id is sent, once, and that no exception escapes into the harness's shutdown.

Standard library only, so the test runs without FastMCP: tests/test_exit_release.py
"""
from __future__ import annotations

import atexit
import json
import urllib.error
import urllib.request

import bridge_command

# Long enough for a bridge on loopback to answer, short enough that a stopped Dia costs a user
# a blink at exit. The plan names 1.5 s; it is the ceiling, not a suggestion.
EXIT_TIMEOUT = 1.5

_registered: dict[str, bool] = {"armed": False}


def payload(agent: str, timeout: float = EXIT_TIMEOUT) -> dict:
    """The one command a dying process sends, in the bridge's own envelope.

    `agent` is not optional and not defaulted: a release without an owner on it is the bug this
    whole unit exists to stop (it closed every session's tabs, 4 Dec).
    """
    return {"cmd": {"type": "release", "agent": agent}, "timeout": timeout}


def send(url: str, token: str, agent: str, timeout: float = EXIT_TIMEOUT) -> tuple[bool, str]:
    """POST the release for `agent`. Returns (sent, why) and never raises.

    A dead bridge is the *expected* case at exit - Dia may have quit hours ago - and a traceback
    printed from an atexit handler lands on top of whatever the harness was saying on its way out.
    """
    timeout = min(float(timeout), EXIT_TIMEOUT)
    refused = bridge_command.bridge_url_refusal(url)
    if refused:
        # Same rule as every other call: this machine only, or nothing goes out.
        return False, refused
    body = json.dumps(payload(agent, timeout)).encode()
    req = urllib.request.Request(
        url.rstrip("/") + "/request",
        data=body,
        headers={"content-type": "application/json", "x-bridge-token": token},
    )
    try:
        with bridge_command.bridge_opener().open(req, timeout=timeout) as r:
            r.read()
        return True, "released"
    except urllib.error.HTTPError as e:
        # The bridge answered and said no (a stale token, a closed session). That is information
        # for a log line, not something to retry on the way out.
        return False, f"refused (HTTP {e.code})"
    except Exception as e:  # noqa: BLE001 - by design: nothing escapes an atexit handler
        return False, f"unreachable ({type(e).__name__})"


def arm(send_release, register=atexit.register) -> bool:
    """Register the exit release once, however many times the caller asks.

    Returns True when *this* call registered it. Idempotent because the server arms it from the
    one place every command passes through, and that place runs for every tool call.
    """
    if _registered["armed"]:
        return False
    _registered["armed"] = True
    register(send_release)
    return True
