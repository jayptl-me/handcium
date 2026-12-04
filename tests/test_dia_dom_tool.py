#!/usr/bin/env python3
"""dia_dom: the debugger-free commands on the main MCP surface (4 Dec 2026).

A Claude session talks to mcp_server.py, not the forwarder. Without a dom tool there, the
WhatsApp tab (where attach fails) had no way in at all.

Held down here: the command type comes from `action` and can never be overridden by args, the
tab is the one named, the action list is closed, and dom_collect waits past its walk.

Run with the box venv (it imports mcp_server, which needs FastMCP):

    .venv/bin/python tests/test_dia_dom_tool.py
"""
from __future__ import annotations

import importlib.util
import os
import sys
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
_spec = importlib.util.spec_from_file_location("dia_server_dom", os.path.join(ROOT, "mcp_server.py"))
server = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(server)


class DiaDom(unittest.TestCase):
    def setUp(self):
        self.saved = server._call
        self.sent = []

        def fake(cmd, timeout=None):
            self.sent.append((dict(cmd), timeout))
            return {"ok": True}

        server._call = fake

    def tearDown(self):
        server._call = self.saved

    def test_action_becomes_the_dom_command_on_the_named_tab(self):
        server.dia_dom("click", 41, {"text": "Export chat", "force": True})
        cmd, _ = self.sent[0]
        self.assertEqual(cmd["type"], "dom_click")
        self.assertEqual(cmd["tabId"], 41)
        self.assertTrue(cmd["force"])

    def test_args_cannot_change_the_type_or_tab(self):
        server.dia_dom("read", 41, {"type": "dom_send", "tabId": 7, "confirm": True})
        cmd, _ = self.sent[0]
        self.assertEqual(cmd["type"], "dom_read")
        self.assertEqual(cmd["tabId"], 41)

    def test_unknown_action_is_refused_and_nothing_is_sent(self):
        with self.assertRaises(Exception):
            server.dia_dom("eval", 41, {})
        self.assertEqual(self.sent, [])

    def test_collect_waits_past_its_budget(self):
        server.dia_dom("collect", 41, {"selector": "#main [data-pre-plain-text]", "budget": 120})
        _, timeout = self.sent[0]
        self.assertGreaterEqual(timeout, 145)

    def test_long_scroll_waits_past_its_steps(self):
        server.dia_dom("scroll", 41, {"direction": "up", "steps": 20, "waitMs": 3000})
        _, timeout = self.sent[0]
        self.assertGreaterEqual(timeout, 85)


if __name__ == "__main__":
    sys.exit(0 if unittest.main(exit=False).result.wasSuccessful() else 1)
