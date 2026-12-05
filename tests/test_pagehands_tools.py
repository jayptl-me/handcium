#!/usr/bin/env python3
"""The three pagehands tools on the MCP surface (dia-mcp pagehands P2, 4 Dec 2026).

WHY: P1 gave ownership an identity (`extension/owners.js`, `agent_lease.py`), but an agent
still had no way to hand a page back - `grep -n "def dia_" mcp_server.py` showed no `claim`,
no `release` and no `close_session`. A release an agent cannot call is the same as no release.

The rules held down here:
  - every one of the three talks to the bridge through `_call`, because `_bridge` is where the
    agent id is stamped: a tool that posted by itself would send no identity and would release
    somebody else's tabs;
  - `dia_release` names back the window the session borrowed and no other, so a session that
    opened a window gives it back and a session that attached to a tab names nothing;
  - `dia_claim` attaches when given a tab, and asks the extension to open one when not;
  - `dia_close_session` releases and then detaches, in that order, and returns the release
    answer whole, so a refused give-back keeps its `why` and `sharedWith`.

Run with the box venv (it imports mcp_server, which needs FastMCP):

    .venv/bin/python tests/test_pagehands_tools.py
"""
from __future__ import annotations

import importlib.util
import json
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SERVER = os.path.join(ROOT, "mcp_server.py")

_spec = importlib.util.spec_from_file_location("dia_server_pagehands", SERVER)
assert _spec is not None and _spec.loader is not None
server = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(server)

import agent_lease  # noqa: E402  (sits beside mcp_server.py, which put the repo root on sys.path)


class Recorder:
    """Stands in for `_call` / `_bridge`: records every command, answers from a table."""

    def __init__(self, replies: dict | None = None, explode: bool = False):
        self.cmds: list[dict] = []
        self.replies = replies or {}
        self.explode = explode

    def __call__(self, cmd, timeout=None):
        self.cmds.append(dict(cmd))
        if self.explode:
            raise AssertionError("this path must not be used")
        return self.replies.get(cmd.get("type"))

    def types(self) -> list[str]:
        return [c.get("type") for c in self.cmds]


class Patched:
    """Swap module globals for one test and put them back, pass or fail.

    Every test here rewires `_call` / `_bridge`; without this a test that patched one and
    failed mid-way would leave the next test talking to a recorder, which is how a suite
    passes on nothing.
    """

    NAMES = ("_call", "_bridge", "_state", "_bridge_alive", "_poller_age", "bridge_opener")

    def __init__(self, **replacements):
        self.replacements = replacements
        self.saved: dict = {}

    def __enter__(self):
        for name in self.NAMES:
            self.saved[name] = getattr(server, name)
        for name, value in self.replacements.items():
            setattr(server, name, value)
        # Fresh session state, so an assertion about what a tool cleared is about this call.
        # `window` is here even though every read is a `.get` today: without it, a future direct
        # `_state["window"]` read under Patched raises KeyError and the failure looks like a bug.
        server._state = {"attached_tab": 99, "current": 7, "window": None}
        server._uids.clear()
        return self

    def __exit__(self, *exc):
        for name, value in self.saved.items():
            setattr(server, name, value)
        return False


def install(recorder: Recorder) -> None:
    """The shape every test wants: `_call` recorded, `_state` fresh (Patched does that)."""
    server._call = recorder


def test_release_surfaces_tabs_it_could_not_close():
    """Fix round 2, finding 1: the tool dropped `unattributed`, so an agent after a worker
    restart saw `{closed: []}` and no hint its tabs were still open - the defect the extension
    report fixed, reintroduced one layer up at the MCP surface."""
    rec = Recorder({"release": {"closed": [], "unattributed": [901, 902]}})
    with Patched():
        install(rec)
        out = server.dia_release()
    assert out == {"closed": [], "unattributed": [901, 902]}, out
    # And the plain release opts into nothing: no flag on the wire.
    assert "includeRecovered" not in rec.cmds[0], rec.cmds[0]
    return "unattributed surfaced, plain release sends no flag"


def test_a_refused_window_reply_carries_the_leftovers_too():
    """The `sharedWith` branch must not swallow the leftover list (finding 1)."""
    why = "that window holds 1 tab(s) that are not ours"
    rec = Recorder({"release": {"closed": [], "windowRemoved": False,
                                "why": why, "sharedWith": [77], "unattributed": [901]}})
    with Patched():
        install(rec)
        server._state["window"] = 3
        out = server.dia_release()
    assert out.get("sharedWith") == [77], out
    assert out.get("unattributed") == [901], out
    return "sharedWith and unattributed both survive"


def test_release_closes_recovered_tabs_only_when_asked():
    """Finding 2 at the tool boundary: the flag is the only path, and it is explicit."""
    rec = Recorder({"release": {"closed": [], "unattributed": [901]}})
    with Patched():
        install(rec)
        server.dia_release()
        plain = dict(rec.cmds[0])
        server.dia_release(include_recovered=True)
        asked = dict(rec.cmds[1])
    assert "includeRecovered" not in plain, plain
    assert asked.get("includeRecovered") is True, asked
    return "plain sends no flag; include_recovered=True sends includeRecovered"


# --------------------------------------------------------------- the rules
def test_release_names_the_window_it_borrowed():
    """The window `dia_claim` borrowed is the one thing that must be named back.

    Measured 4 Dec 2026: `dia_claim` asked for a window, never remembered it, and `dia_release`
    sent a bare release - so the shared window stayed claimed with Dia's parked start page in it
    for ever, skipped by both sweeps. A release that does not name it is the leak, not the fix.
    """
    rec = Recorder({"release": {"closed": [11, 12], "windowRemoved": True}})
    with Patched():
        install(rec)
        server._state["window"] = 3
        out = server.dia_release()
        left = server._state["window"]
        cleared = (server._state["attached_tab"], server._state["current"])
    assert len(rec.cmds) == 1, rec.cmds
    assert rec.cmds[0]["type"] == "release", rec.cmds[0]
    assert rec.cmds[0].get("windowId") == 3, rec.cmds[0]
    assert out == {"closed": [11, 12], "windowRemoved": True}, out
    assert left is None, left          # given back, so never named again
    assert cleared == (None, None), cleared
    return "release names window 3, says it was removed, forgets it"


def test_a_release_with_no_borrowed_window_names_none():
    """The legacy-safe half, and the old row this replaced: no lease, no window id.

    A release by a session that attached to a tab of ours must never name a window - that tab
    may be sitting in a window of Jay's, and naming it would offer it to the extension.
    """
    rec = Recorder({"release": {"closed": [11]}})
    with Patched():
        install(rec)
        out = server.dia_release()
    assert len(rec.cmds) == 1, rec.cmds
    assert "windowId" not in rec.cmds[0], rec.cmds[0]
    assert out == {"closed": [11]}, out
    return "no lease, no windowId, closed [11]"


def test_a_refused_release_keeps_the_window_for_the_next_call():
    """P7's rule reaching the MCP surface: another agent is still in it, so keep the claim.

    If this row forgets the window, the next `dia_release` can never give it back and the
    window is stranded exactly as before the fix.
    """
    rec = Recorder({"release": {"closed": [], "windowRemoved": False,
                                "why": "that window holds 2 tab(s) that are not ours",
                                "sharedWith": [77]}})
    with Patched():
        install(rec)
        server._state["window"] = 3
        out = server.dia_release()
        left = server._state["window"]
    assert rec.cmds[0].get("windowId") == 3, rec.cmds[0]
    assert left == 3, left
    assert out.get("windowRemoved") is False, out
    assert out.get("sharedWith") == [77], out
    assert "not ours" in str(out.get("why")), out
    return "refused, window 3 kept, sharedWith [77]"


def test_a_refusal_with_no_other_agent_forgets_the_window():
    """Jay's page or a leftover start page: the extension gave the claim up, so must we."""
    rec = Recorder({"release": {"closed": [], "windowRemoved": False,
                                "why": "that window holds 1 tab(s) that are not ours"}})
    with Patched():
        install(rec)
        server._state["window"] = 3
        out = server.dia_release()
        left = server._state["window"]
    assert left is None, left
    assert out.get("windowRemoved") is False, out
    assert "sharedWith" not in out, out
    return "refused with no sharer, window forgotten"


def test_every_tool_reaches_call_and_none_goes_round_it():
    """The agent id is stamped in `_bridge`; a tool that posted itself would send none."""
    for name, fn, replies in (
        ("dia_claim", lambda: server.dia_claim(url="https://example.com/"),
         {"claim": {"tabId": 5, "windowId": 2}}),
        ("dia_release", server.dia_release, {"release": {"closed": []}}),
        ("dia_close_session", server.dia_close_session,
         {"release": {"closed": []}, "detach": "detached"}),
    ):
        call = Recorder(replies)
        bridge = Recorder(explode=True)   # anything reaching the transport directly lands here
        with Patched():
            server._call = call
            server._bridge = bridge
            fn()
        assert call.cmds, f"{name} never reached _call"
        assert bridge.cmds == [], f"{name} bypassed _call: {bridge.cmds}"
    return "3/3 through _call, 0 through _bridge"


def test_patching_call_blinds_all_three():
    """The negative control: with `_call` dead, a tool must fail - if it still works, it
    reached the bridge some other way and the identity test above would have missed it."""
    for name, fn in (
        ("dia_claim", lambda: server.dia_claim(tab_id=5)),
        ("dia_release", server.dia_release),
        ("dia_close_session", server.dia_close_session),
    ):
        with Patched():
            server._call = Recorder(explode=True)
            server._bridge = Recorder({"ok": True, "result": {}})   # a bypass would succeed here
            try:
                fn()
            except AssertionError as e:
                assert "must not be used" in str(e), e
                continue
            raise AssertionError(f"{name} still worked with _call patched out: it bypassed _call")
    return "3/3 fail when _call is dead"


def test_claim_with_a_tab_id_attaches_to_it():
    rec = Recorder({"attach": {"tabId": 42}, "list_tabs": [{"tabId": 42, "windowId": 9}]})
    with Patched():
        install(rec)
        out = server.dia_claim(tab_id=42)
        attached_now = server._state["attached_tab"]
        # INSIDE the block: `Patched.__exit__` restores the saved state, whose "window" is None,
        # so this line read there could never fail. The row is that a claim by tab id borrows no
        # window, and a row that cannot fail does not say that (grade of 6c25f98, 4 Dec 2026).
        assert server._state.get("window") is None, server._state
    assert rec.types() == ["attach", "list_tabs"], rec.cmds
    assert rec.cmds[0]["tabId"] == 42, rec.cmds[0]
    assert "claim" not in rec.types(), rec.cmds
    assert out == {"tabId": 42, "windowId": 9}, out
    assert attached_now == 42, attached_now
    return "attach tabId=42, window 9, no window borrowed"


def test_claim_without_a_tab_id_asks_the_extension_to_open_one():
    rec = Recorder({"claim": {"tabId": 7, "windowId": 3}})
    with Patched():
        install(rec)
        out = server.dia_claim(url="https://example.com/x")
    # P5 (4 Dec): the shared window is asked for first, so the tab is not created into
    # whichever window happens to be in front. This fake answers nothing for `ensure_window`,
    # which is the graceful path - the claim still goes out and still opens a page.
    assert rec.types() == ["ensure_window", "claim"], rec.cmds
    assert "windowId" not in rec.cmds[1], rec.cmds[1]
    assert rec.cmds[1]["url"] == "https://example.com/x", rec.cmds[1]
    assert rec.cmds[1]["active"] is False, rec.cmds[1]   # never takes Jay's screen
    assert out == {"tabId": 7, "windowId": 3}, out
    with Patched():
        install(Recorder({"claim": {"tabId": 7, "windowId": 3}}))
        server.dia_claim(url="https://example.com/x")
        borrowed = server._state["window"]
    assert borrowed == 3, borrowed
    return "ensure_window, then claim url given, window 3 recorded"


def test_close_session_releases_then_detaches_and_gives_the_window_back():
    rec = Recorder({"release": {"closed": [21], "windowRemoved": True}, "detach": "detached"})
    with Patched():
        install(rec)
        server._state["window"] = 4
        out = server.dia_close_session()
    assert rec.types() == ["release", "detach"], rec.cmds
    assert rec.cmds[0].get("windowId") == 4, rec.cmds
    assert "windowId" not in rec.cmds[1], rec.cmds[1]
    # Whole dict on purpose: the stub already answers `windowRemoved: True`, and the old
    # assertion dropped it - so this row pinned the loss it was supposed to catch.
    assert out == {"closed": [21], "windowRemoved": True, "detached": "detached"}, out
    return "release window 4 then detach, closed [21], windowRemoved True"


def test_close_session_carries_a_refused_window_answer_whole():
    """A refused give-back must be visible on the recommended last call (4 Dec 2026).

    `dia_release` answers `windowRemoved: false` with `why` and `sharedWith` when another
    agent's page is still in the window. `dia_close_session` is the call a session makes last,
    so throwing that answer away left a caller unable to tell a window given back from one
    refused - the one thing it needs to know before it stops.
    """
    why = "that window holds 1 tab(s) that are not ours"
    rec = Recorder({"release": {"closed": [], "windowRemoved": False,
                                "why": why, "sharedWith": [88]},
                    "detach": "detached"})
    with Patched():
        install(rec)
        server._state["window"] = 4
        out = server.dia_close_session()
    assert rec.types() == ["release", "detach"], rec.cmds
    assert out == {"closed": [], "windowRemoved": False, "why": why,
                   "sharedWith": [88], "detached": "detached"}, out
    return "refusal reason and sharer survive the close"


def test_release_twice_is_a_no_op_and_an_empty_session_does_not_raise():
    # The plan's case (pagehands P2): a second release closes nothing and says so by returning
    # an empty list, and a session that claimed nothing releases nothing without raising.
    rec = Recorder({"release": {"closed": []}})
    with Patched():
        install(rec)
        first = server.dia_release()
        second = server.dia_release()
    assert first == {"closed": []}, first
    assert second == {"closed": []}, second
    assert rec.types() == ["release", "release"], rec.cmds
    return "second release closed nothing, no raise"


# ------------------------------------------------- the identity on the wire
class _FakeResponse:
    def __init__(self, payload: dict):
        self.payload = payload
        self.status = 200

    def read(self) -> bytes:
        return json.dumps(self.payload).encode()

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def test_every_command_carries_the_same_agent_id():
    """Stamped once, in `_bridge`; this drives the real `_call` path to prove it end to end."""
    sent: list[dict] = []

    def fake_urlopen(req, timeout=None, **_kw):
        payload = json.loads(req.data.decode())
        sent.append(payload)
        kind = payload["cmd"].get("type")
        if kind == "list_tabs":
            result: object = [{"tabId": 5, "windowId": 2}]
        elif kind == "release":
            result = {"closed": [5]}
        else:
            result = {"tabId": 5, "windowId": 2}
        return _FakeResponse({"ok": True, "result": result})

    class _FakeOpener:
        """Every command now leaves through `bridge_opener()`, so this is where to stand."""

        def open(self, req, timeout=None, **_kw):
            return fake_urlopen(req, timeout=timeout)

    with Patched():
        server._bridge_alive = lambda: True
        server._poller_age = lambda: 0.0
        server.bridge_opener = lambda: _FakeOpener()
        server.dia_claim(tab_id=5)          # attaches; borrows no window
        server.dia_release()                # so this release names none
        server.dia_claim(url="https://example.com/")   # this one borrows window 2
        server.dia_release()                # and this one must say so on the wire
        server.dia_close_session()          # already given back, so names none again

    assert sent, "nothing reached the bridge"
    agents = {p["cmd"].get("agent") for p in sent}
    assert agents == {agent_lease.AGENT_ID}, agents
    assert agent_lease.AGENT_ID == getattr(server, "AGENT_ID"), server.AGENT_ID
    assert agent_lease.AGENT_ID and "/" not in agent_lease.AGENT_ID, agent_lease.AGENT_ID
    releases = [p["cmd"] for p in sent if p["cmd"].get("type") == "release"]
    assert len(releases) == 3, sent
    assert "windowId" not in releases[0], releases[0]      # claim by tab id borrowed nothing
    assert releases[1].get("windowId") == 2, releases[1]   # the borrowed one, named back
    assert "windowId" not in releases[2], releases[2]      # given back already
    return f"{len(sent)} commands, one agent id, the borrowed window named once"


# -------------------------------------------------------------------- no pytest
def run_all() -> int:
    tests = [(n, f) for n, f in sorted(globals().items())
             if n.startswith("test_") and callable(f)]
    failures = 0
    for name, fn in tests:
        try:
            detail = fn()
            print(f"[PASS] {name}" + (f"  {detail}" if isinstance(detail, str) and detail else ""))
        except AssertionError as e:
            failures += 1
            print(f"[FAIL] {name}  {e}")
        except Exception as e:  # noqa: BLE001
            failures += 1
            print(f"[ERROR] {name}  {type(e).__name__}: {e}")
    print(f"\n{len(tests) - failures}/{len(tests)} tests passed")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(run_all())
