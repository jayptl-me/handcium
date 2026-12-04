#!/usr/bin/env python3
"""Two callers, two pages, one server: a read must never be stamped with the other page's tab.

Why this test exists (4 Dec 2026). Two lanes read through ONE Dia extension and one lane's page read
came back with a different document — row 6 of the ten-turns receipt, later ruled VOID because the
instrument had been measured instead of the product. The live read-race probe then measured the
mechanism at the extension: a command that names its tab is routed correctly (16/16 under
concurrency), and a command that names none follows the worker's last attachment
(`extension/background.js:643`).

This test is the server-side half of the same question, and it is about *when* the tab gets named.
`_use_page()` attaches and writes the tab into `_state["attached_tab"]`; the read's `_call()` then
stamps the command from that same global at call time (`mcp_server.py:196-203`). Two tool calls
running at once in one server share that one slot, so the second caller's `_use_page()` can land
between the first caller's `_use_page()` and its `_call()` — and the first caller's read is stamped
with the second's tab. Nothing raises; the answer looks like a normal page read.

The transport is stubbed at `_bridge`, not at `_call`: patching `_call` would have skipped `_tabbed`
and measured nothing. A barrier inside the stub's `Page.bringToFront` (which `_use_page` sends after
writing the tab and before the read is stamped) forces the interleaving without relying on timing.

Run it either way:

    python tests/test_concurrent_pages.py
    python -m unittest tests.test_concurrent_pages
"""
from __future__ import annotations

import importlib.util
import os
import threading
import unittest
from threading import BrokenBarrierError

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SERVER = os.path.join(ROOT, "mcp_server.py")

_spec = importlib.util.spec_from_file_location("dia_server_concurrency", SERVER)
assert _spec is not None and _spec.loader is not None
server = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(server)

TABS = [
    {"tabId": 101, "title": "One", "url": "https://one.test/", "active": True},
    {"tabId": 202, "title": "Two", "url": "https://two.test/", "active": False},
]


class BarrierBridge:
    """Answers the bridge envelope, and holds both callers at `Page.bringToFront`."""

    def __init__(self, parties: int = 2) -> None:
        self.calls: list[dict] = []
        self.evals: list[dict] = []
        self.barrier = threading.Barrier(parties, timeout=10)
        self.lock = threading.Lock()

    def __call__(self, cmd, timeout=None):
        kind = cmd.get("type")
        with self.lock:
            self.calls.append(dict(cmd))
        if kind == "list_tabs":
            return {"ok": True, "result": list(TABS)}
        if kind == "attach":
            return {"ok": True, "result": {"tabId": cmd.get("tabId")}}
        if kind == "cdp":
            # `_use_page` writes the page's tab just before this command, and the read is stamped
            # just after it. Meeting here means both callers have published a tab before either
            # read is stamped - the exact window the race lives in.
            try:
                self.barrier.wait()
            except BrokenBarrierError:
                raise AssertionError("the two callers never met at Page.bringToFront; the test "
                                     "could not force the interleaving it is about")
            return {"ok": True, "result": {}}
        if kind == "eval":
            with self.lock:
                self.evals.append(dict(cmd))
            return {"ok": True, "result": {"value": "ok"}}
        return {"ok": True, "result": {}}


class ConcurrentReadsDoNotShareATabTest(unittest.TestCase):
    def setUp(self) -> None:
        server._pages.clear()
        server._tab_to_page.clear()
        server._uids.clear()
        server._net_ids.clear()
        server._console_ids.clear()
        server._state["attached_tab"] = None
        server._state["current"] = None
        server._set_caller_tab(None)
        setattr(server, "_next_page_id", 1)
        self.stub = BarrierBridge()
        self.saved = (server._bridge, server._poller_age, server._wake_dia)
        setattr(server, "_bridge", self.stub)
        setattr(server, "_poller_age", lambda: 0.0)
        setattr(server, "_wake_dia", lambda *a, **k: False)

    def tearDown(self) -> None:
        bridge, poller_age, wake = self.saved
        setattr(server, "_bridge", bridge)
        setattr(server, "_poller_age", poller_age)
        setattr(server, "_wake_dia", wake)

    def test_each_concurrent_read_is_stamped_with_its_own_page(self) -> None:
        errors: list[str] = []
        started = threading.Barrier(3)

        def read(page_id: int) -> None:
            try:
                started.wait(timeout=10)
                server.evaluate_script(pageId=page_id, function="() => document.title")
            except Exception as exc:                      # recorded, never swallowed
                errors.append(f"page {page_id}: {type(exc).__name__}: {exc}")

        one = threading.Thread(target=read, args=(1,), daemon=True)
        two = threading.Thread(target=read, args=(2,), daemon=True)
        one.start(); two.start()
        started.wait(timeout=10)
        one.join(20); two.join(20)

        self.assertEqual(errors, [], f"a read raised instead of answering: {errors}")
        self.assertEqual(len(self.stub.evals), 2,
                         f"expected exactly two stamped reads, saw {self.stub.evals}")
        stamped = sorted(int(e.get("tabId") or 0) for e in self.stub.evals)
        self.assertEqual(stamped, [101, 202],
                         "a concurrent read was stamped with another page's tab: stamped "
                         f"{stamped}, so the read ran against the wrong tab and would have "
                         f"returned the wrong document (commands: "
                         f"{[c.get('type') for c in self.stub.calls]})")


if __name__ == "__main__":
    unittest.main(verbosity=2)
